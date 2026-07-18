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
 * loadImage(path) — the full load flow (BUILD.md Phase 5.1):
 * LoadImage (stages 1–2, with spinner + inference-time toast), then
 * SuggestPlaneCount, then SlicePlanes with the chosen k → first preview.
 */
export async function loadImage(path) {
  if (!path || state.busy) return;
  setBusy(true);
  try {
    const info = await apiLoadImage(path);
    state.image = info;

    // Show the file in the top bar (full path in the hover tooltip).
    const pathEl = document.getElementById("image-path");
    pathEl.textContent = path.split(/[\\/]/).pop();
    pathEl.title = path;

    showToast(`Depth map ready in ${formatMs(info.inferenceMs)}`, "success");

    // Auto-detect the plane count, then slice. When the user has pinned a
    // manual plane count (state.planeCount > 0) the suggestion is only
    // displayed, not applied — the user always has the final word (§6.5).
    setBusy(true, "Detecting planes…");
    const suggested = await suggestPlaneCount();
    const k = state.planeCount > 0 ? state.planeCount : suggested;
    await slicePlanes(k);

    enableControls();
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
