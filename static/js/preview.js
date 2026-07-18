// preview.js — the single debounced preview refresh loop (CLAUDE.md §5).
//
// Every state change that affects the preview funnels through refreshPreview()
// — nothing else in the frontend may call apiGetPlanePreview. The 150 ms
// debounce means a user dragging a slider fires ONE backend call for the
// settled value, not dozens along the way.

import { apiGetPlanePreview } from "./api.js";
import { state } from "./state.js";
import { debounce } from "./helpers.js";
import { showToast } from "./components.js";

const REFRESH_DEBOUNCE_MS = 150;

// inFlight/dirtyAgain implement a simple "latest wins" loop: if the state
// changes while a preview is being rendered, one more refresh runs right
// after — intermediate states are skipped, the final state is never missed.
let inFlight = false;
let dirtyAgain = false;

/** Builds the PreviewRequest from current state — the one source of truth. */
export function previewRequest() {
  return {
    planeIds: state.selectedPlaneIds,
    featherPx: state.featherPx,
    morphKernelPx: state.morphKernelPx,
    invert: state.invertSelection,
    backgroundHex: state.jpgBackgroundHex,
  };
}

async function doRefresh() {
  if (!state.image) return; // nothing loaded yet
  if (inFlight) {
    dirtyAgain = true; // remember that the settled state changed again
    return;
  }
  inFlight = true;

  const img = document.getElementById("preview-image");
  const timing = document.getElementById("preview-timing");
  try {
    const t0 = performance.now();
    const b64 = await apiGetPlanePreview(previewRequest());
    const ms = Math.round(performance.now() - t0);

    img.src = `data:image/png;base64,${b64}`;
    document.getElementById("preview-frame").classList.remove("hidden");
    document.getElementById("preview-drop-hint").classList.add("hidden");

    // The unobtrusive timing badge keeps the <150 ms promise honest.
    timing.textContent = `preview ${ms} ms`;
    timing.classList.remove("hidden");
  } catch (err) {
    showToast(`Preview failed: ${err}`, "error");
  } finally {
    inFlight = false;
    if (dirtyAgain) {
      dirtyAgain = false;
      doRefresh(); // render the state that arrived while we were busy
    }
  }
}

/**
 * refreshPreview() — request a preview refresh. Debounced: call it as often
 * as you like (every slider tick), only the settled value hits Go.
 */
export const refreshPreview = debounce(doRefresh, REFRESH_DEBOUNCE_MS);

/**
 * refreshPreviewNow() — immediate refresh, for discrete events (image loaded,
 * chip clicked) where waiting out the debounce would just feel laggy.
 */
export function refreshPreviewNow() {
  doRefresh();
}

export function initPreview() {
  // Nothing to wire at startup: the refresh loop is driven entirely by the
  // other modules calling refreshPreview()/refreshPreviewNow().
}
