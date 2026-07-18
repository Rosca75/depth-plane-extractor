// image.js — the open/load flow: pick (or drop) a file, load it, run depth
// inference, then auto-suggest a plane count and produce the first preview.

import { apiSelectImageFile, apiLoadImage, apiOnFileDrop, apiOnProgress } from "./api.js";
import { state } from "./state.js";
import { showToast } from "./components.js";
import { formatMs } from "./helpers.js";
import { slicePlanes } from "./planes.js";
import { suggestPlaneCount, enableControls } from "./settings.js";

/**
 * setBusy(on, text) — toggle the busy overlay in the preview zone. Shared by
 * the load flow here and the export/copy flows in export.js. Resets the
 * progress bar so a fresh operation never shows the previous one's fill.
 */
export function setBusy(on, text = "Analyzing depth…") {
  state.busy = on;
  const overlay = document.getElementById("preview-busy");
  document.getElementById("preview-busy-text").textContent = text;
  document.getElementById("preview-progress").style.width = "0%";
  overlay.classList.toggle("hidden", !on);
  document.getElementById("btn-open").disabled = on;
}

/**
 * Progress events from the backend (LoadImage / ExportPlanes /
 * CopyPlanesToClipboard) drive the bar and the step label live (item 4).
 */
function onProgress(evt) {
  if (!state.busy || !evt) return;
  document.getElementById("preview-progress").style.width = `${evt.percent}%`;
  if (evt.message) {
    document.getElementById("preview-busy-text").textContent = evt.message;
  }
}

/**
 * showEngineError(message) — render the actionable engine-missing message
 * (with its download URLs) in the preview zone instead of a lost toast.
 */
function showEngineError(message) {
  const hint = document.getElementById("preview-drop-hint");
  hint.classList.remove("hidden");
  hint.innerHTML = "";
  const icon = document.createElement("div");
  icon.className = "drop-hint-icon";
  icon.textContent = "⚠️";
  hint.appendChild(icon);
  // One <p> per line keeps the URLs readable; textContent keeps it safe.
  for (const line of String(message).split("\n")) {
    const p = document.createElement("p");
    p.className = "drop-hint-sub";
    p.textContent = line;
    hint.appendChild(p);
  }
}

/**
 * askLoadOptions(path) — show the item-0 dialog and resolve to a LoadRequest,
 * or null if cancelled. The two reductions (dimensions / quality) are
 * independent checkboxes, so the user can keep the original (both off), reduce
 * one, or reduce both at once. A reduction's slider is only read when its
 * checkbox is ticked; otherwise the corresponding request field stays 0
 * (meaning "no change"), exactly as the backend expects.
 */
function askLoadOptions(path) {
  return new Promise((resolve) => {
    const dialog = document.getElementById("load-options-dialog");
    document.getElementById("load-options-file").textContent = path.split(/[\\/]/).pop();

    const resizeOn = document.getElementById("load-resize-on");
    const qualityOn = document.getElementById("load-quality-on");
    const resizePct = document.getElementById("load-resize-pct");
    const qualityPct = document.getElementById("load-quality-pct");
    const resizeValue = document.getElementById("load-resize-value");
    const qualityValue = document.getElementById("load-quality-value");

    // A slider is only interactive while its checkbox is ticked — this makes
    // the "leave off to keep original" rule obvious at a glance.
    const syncEnabled = () => {
      resizePct.disabled = !resizeOn.checked;
      qualityPct.disabled = !qualityOn.checked;
    };
    // Keep the little value labels next to each slider in sync as they drag.
    const syncResizeLabel = () => { resizeValue.textContent = `${resizePct.value}%`; };
    const syncQualityLabel = () => { qualityValue.textContent = String(qualityPct.value); };

    const done = (result) => {
      dialog.close();
      okBtn.removeEventListener("click", onOk);
      cancelBtn.removeEventListener("click", onCancel);
      dialog.removeEventListener("cancel", onDialogCancel);
      resizeOn.removeEventListener("change", syncEnabled);
      qualityOn.removeEventListener("change", syncEnabled);
      resizePct.removeEventListener("input", syncResizeLabel);
      qualityPct.removeEventListener("input", syncQualityLabel);
      resolve(result);
    };
    const onOk = () => {
      done({
        path,
        resizePct: resizeOn.checked ? Number(resizePct.value) : 0,
        recompressQuality: qualityOn.checked ? Number(qualityPct.value) : 0,
      });
    };
    const onCancel = () => done(null);
    const onDialogCancel = (e) => { e.preventDefault(); done(null); }; // Esc key

    const okBtn = document.getElementById("load-options-ok");
    const cancelBtn = document.getElementById("load-options-cancel");
    okBtn.addEventListener("click", onOk);
    cancelBtn.addEventListener("click", onCancel);
    dialog.addEventListener("cancel", onDialogCancel);
    resizeOn.addEventListener("change", syncEnabled);
    qualityOn.addEventListener("change", syncEnabled);
    resizePct.addEventListener("input", syncResizeLabel);
    qualityPct.addEventListener("input", syncQualityLabel);
    syncEnabled();
    syncResizeLabel();
    syncQualityLabel();
    dialog.showModal();
  });
}

/**
 * finishLoad(info) — the shared tail of every pipeline-restarting flow
 * (image load, crop, reset crop): store the ImageInfo, auto-suggest a plane
 * count, slice, and enable the controls. Exported for crop.js.
 */
export async function finishLoad(info) {
  state.image = info;
  showToast(`Depth map ready in ${formatMs(info.inferenceMs)}`, "success");

  // Auto-detect the plane count, then slice. When the user has pinned a
  // manual plane count (state.planeCount > 0) the suggestion is only
  // displayed, not applied — the user always has the final word (§6.5).
  setBusy(true, "Detecting planes…");
  const suggested = await suggestPlaneCount();
  const k = state.planeCount > 0 ? state.planeCount : suggested;
  await slicePlanes(k);

  enableControls();
}

/**
 * loadImage(path) — the full load flow (BUILD.md Phase 5.1): the item-0
 * options dialog, LoadImage (stages 1–2, with progress bar), then
 * SuggestPlaneCount and SlicePlanes with the chosen k → first preview.
 */
export async function loadImage(path) {
  if (!path || state.busy) return;
  const req = await askLoadOptions(path);
  if (!req) return; // dialog cancelled
  setBusy(true);
  try {
    const info = await apiLoadImage(req);

    // Show the file in the top bar (full path in the hover tooltip).
    const pathEl = document.getElementById("image-path");
    pathEl.textContent = path.split(/[\\/]/).pop();
    pathEl.title = path;

    await finishLoad(info);
  } catch (err) {
    // A missing engine (DLL/model) produces a multi-line actionable message —
    // render it in the preview zone where there is room to read it.
    const msg = String(err?.message ?? err);
    if (msg.includes("not found")) {
      showEngineError(msg);
    } else {
      showToast(`Could not load image: ${msg}`, "error");
    }
  } finally {
    setBusy(false);
  }
}

export function initImage() {
  // "Open image…" button → native file dialog → load.
  document.getElementById("btn-open").addEventListener("click", async () => {
    try {
      const path = await apiSelectImageFile();
      if (path) await loadImage(path); // "" = user cancelled the dialog
    } catch (err) {
      showToast(`Could not open file dialog: ${err}`, "error");
    }
  });

  // Native drag-and-drop onto the preview zone (real paths via Wails).
  apiOnFileDrop((paths) => {
    if (paths && paths.length > 0) loadImage(paths[0]);
  });

  // Backend progress events → the busy overlay's bar (item 4).
  apiOnProgress(onProgress);
}
