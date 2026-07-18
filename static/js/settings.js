// settings.js — sliders/inputs ↔ state, auto-k suggestion display, and the
// settings JSON load/save (smartplanedetection_default.json via the backend).

import {
  apiSuggestPlaneCount,
  apiLoadSettings,
  apiSaveSettings,
} from "./api.js";
import { state } from "./state.js";
import { showToast } from "./components.js";
import { refreshPreview } from "./preview.js";
import { slicePlanes } from "./planes.js";
import { enableRefineControls } from "./refine.js";

/**
 * suggestPlaneCount() — run the silhouette sweep, remember + display the
 * scores, and return the suggested k. The caller decides whether to apply it.
 */
export async function suggestPlaneCount() {
  const suggestion = await apiSuggestPlaneCount();
  state.suggestedK = suggestion.bestK;
  state.silhouetteScores = suggestion.scores;
  renderSilhouetteScores();
  return suggestion.bestK;
}

/**
 * renderSilhouetteScores() — small monospace line under the plane-count
 * slider, e.g. "k: 2→0.69 3→0.70★ 4→0.61", so the user sees how confident
 * (or flat) the suggestion is (§6.5).
 */
function renderSilhouetteScores() {
  const el = document.getElementById("silhouette-scores");
  if (!state.silhouetteScores) {
    el.classList.add("hidden");
    return;
  }
  const parts = Object.keys(state.silhouetteScores)
    .map(Number)
    .sort((a, b) => a - b)
    .map((k) => {
      const star = k === state.suggestedK ? "★" : "";
      return `${k}→${state.silhouetteScores[k].toFixed(2)}${star}`;
    });
  el.textContent = `silhouette  ${parts.join("  ")}`;
  el.classList.remove("hidden");
}

/** planeCountLabel(n) — "Auto" for 0, otherwise the number itself. */
function planeCountLabel(n) {
  return n === 0 ? "Auto" : String(n);
}

/** currentSettings() — snapshot of the UI state in the Go Settings shape. */
function currentSettings() {
  return {
    planeCount: state.planeCount,
    featherPx: state.featherPx,
    morphKernelPx: state.morphKernelPx,
    kRangeMin: 2,
    kRangeMax: 6,
    exportFormat: state.exportFormat,
    jpgBackgroundHex: state.jpgBackgroundHex,
    exportScalePct: state.exportScalePct,
    jpgQuality: state.jpgQuality,
    lastDirectory: state.image ? state.image.path : "",
  };
}

/**
 * applySettings(s) — push loaded settings into state AND the controls.
 * A zero-valued exportFormat means "no settings file yet" — keep defaults.
 */
function applySettings(s) {
  if (!s || !s.exportFormat) return;
  state.planeCount = s.planeCount ?? 0;
  state.featherPx = s.featherPx ?? 4;
  state.morphKernelPx = s.morphKernelPx ?? 7;
  state.exportFormat = s.exportFormat;
  state.jpgBackgroundHex = s.jpgBackgroundHex || "#ffffff";
  state.exportScalePct = s.exportScalePct || 100;
  state.jpgQuality = s.jpgQuality || 92;

  document.getElementById("plane-count").value = state.planeCount;
  document.getElementById("plane-count-value").textContent = planeCountLabel(state.planeCount);
  document.getElementById("feather").value = state.featherPx;
  document.getElementById("feather-value").textContent = `${state.featherPx} px`;
  document.getElementById("morph-kernel").value = state.morphKernelPx;
  document.getElementById("morph-value").textContent = `${state.morphKernelPx} px`;
  document.getElementById("export-format").value = state.exportFormat;
  document.getElementById("jpg-background").value = state.jpgBackgroundHex;
  document.getElementById("export-scale").value = state.exportScalePct;
  document.getElementById("export-scale-value").textContent = `${state.exportScalePct}%`;
  document.getElementById("jpg-quality").value = state.jpgQuality;
  document.getElementById("jpg-quality-value").textContent = String(state.jpgQuality);
  updateBackgroundEnabled();
}

/** The background colour picker and quality slider only matter for JPG output. */
function updateBackgroundEnabled() {
  const notJpg = state.exportFormat !== "jpg" || !state.image;
  document.getElementById("jpg-background").disabled = notJpg;
  document.getElementById("jpg-quality").disabled = notJpg;
}

/**
 * enableControls() — called once an image is loaded: every settings control
 * becomes interactive (they start disabled so a fresh app can't fire
 * backend calls that would only error).
 */
export function enableControls() {
  for (const id of [
    "plane-count", "feather", "morph-kernel",
    "export-format", "export-scale", "invert-selection",
    "btn-copy", "btn-export", "btn-save-settings", "btn-auto-k", "btn-crop",
  ]) {
    document.getElementById(id).disabled = false;
  }
  enableRefineControls();
  updateBackgroundEnabled();
}

export function initSettings() {
  // Load saved settings BEFORE the first render (BUILD.md Phase 5.3); if the
  // backend has none (or Phase 6 isn't wired yet) this is a silent no-op.
  apiLoadSettings().then(applySettings).catch(() => {});

  // --- Plane count slider: 0 = Auto, 2–6 = manual ------------------------
  const planeCount = document.getElementById("plane-count");
  const planeCountValue = document.getElementById("plane-count-value");
  planeCount.addEventListener("input", () => {
    let n = Number(planeCount.value);
    if (n === 1) {
      // A single plane is meaningless (k-means needs k ≥ 2); snap 1 → 2 so
      // the slider effectively goes Auto, 2, 3, … 6.
      n = 2;
      planeCount.value = 2;
    }
    state.planeCount = n;
    planeCountValue.textContent = planeCountLabel(n);
    if (!state.image) return;
    // Manual k slices directly; Auto re-applies the current suggestion.
    const k = n > 0 ? n : (state.suggestedK || 3);
    slicePlanes(k); // slicePlanes refreshes the preview itself
  });

  // --- "Auto-detect planes" button (top bar) -----------------------------
  document.getElementById("btn-auto-k").addEventListener("click", async () => {
    if (!state.image) return;
    try {
      const k = await suggestPlaneCount();
      state.planeCount = 0; // back to Auto mode
      planeCount.value = 0;
      planeCountValue.textContent = "Auto";
      showToast(`Suggested ${k} planes`, "info");
      await slicePlanes(k);
    } catch (err) {
      showToast(`Auto-detect failed: ${err}`, "error");
    }
  });

  // --- Feather slider (the key control — debounced via refreshPreview) ---
  const feather = document.getElementById("feather");
  feather.addEventListener("input", () => {
    state.featherPx = Number(feather.value);
    document.getElementById("feather-value").textContent = `${state.featherPx} px`;
    refreshPreview(); // debounced: only the settled value hits Go
  });

  // --- Morphology kernel slider ------------------------------------------
  const morph = document.getElementById("morph-kernel");
  morph.addEventListener("input", () => {
    state.morphKernelPx = Number(morph.value);
    document.getElementById("morph-value").textContent = `${state.morphKernelPx} px`;
    refreshPreview();
  });

  // --- Export format + JPG background ------------------------------------
  const format = document.getElementById("export-format");
  format.addEventListener("change", () => {
    state.exportFormat = format.value;
    updateBackgroundEnabled();
  });
  const bg = document.getElementById("jpg-background");
  bg.addEventListener("input", () => {
    state.jpgBackgroundHex = bg.value;
  });

  // --- Output size (export/copy scale %) + JPG quality (item 2) ----------
  // These only affect export/copy, never the preview — no refresh needed.
  const scale = document.getElementById("export-scale");
  scale.addEventListener("input", () => {
    state.exportScalePct = Number(scale.value);
    document.getElementById("export-scale-value").textContent = `${state.exportScalePct}%`;
  });
  const quality = document.getElementById("jpg-quality");
  quality.addEventListener("input", () => {
    state.jpgQuality = Number(quality.value);
    document.getElementById("jpg-quality-value").textContent = String(state.jpgQuality);
  });

  // --- Save settings -------------------------------------------------------
  document.getElementById("btn-save-settings").addEventListener("click", async () => {
    try {
      await apiSaveSettings(currentSettings());
      showToast("Settings saved", "success");
    } catch (err) {
      showToast(`Could not save settings: ${err}`, "error");
    }
  });
}
