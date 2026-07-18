// crop.js — PowerPoint-style crop mode over the preview (item 1).
//
// The crop rectangle lives in FRACTIONS of the image (0–1 on both axes),
// rendered as % positions inside #preview-frame (which wraps the <img>
// exactly). Fractions are what the backend expects too, so the same numbers
// flow straight into apiCropImage — no pixel-coordinate juggling anywhere.

import { apiCropImage, apiResetCrop } from "./api.js";
import { state } from "./state.js";
import { showToast } from "./components.js";
import { setBusy, finishLoad } from "./image.js";

// The live crop rect (fractions). Reset to nearly-full on every mode entry.
let rect = { x0: 0.05, y0: 0.05, x1: 0.95, y1: 0.95 };
let cropMode = false;

// Active pointer gesture: null, or { handle, startX, startY, startRect }.
// handle is "move" or one of "nw n ne e se s sw w".
let gesture = null;

const MIN_FRAC = 0.02; // the rect can never collapse below 2 % of the image

/** el(id) — tiny document.getElementById shorthand for this module. */
function el(id) {
  return document.getElementById(id);
}

/** renderRect() — position #crop-rect from the fractional rect. */
function renderRect() {
  const r = el("crop-rect");
  r.style.left = `${rect.x0 * 100}%`;
  r.style.top = `${rect.y0 * 100}%`;
  r.style.width = `${(rect.x1 - rect.x0) * 100}%`;
  r.style.height = `${(rect.y1 - rect.y0) * 100}%`;
}

/** setCropMode(on) — toggle overlay visibility and swap the top-bar buttons. */
function setCropMode(on) {
  cropMode = on;
  el("crop-overlay").classList.toggle("hidden", !on);
  el("btn-crop").classList.toggle("hidden", on);
  el("btn-crop-apply").classList.toggle("hidden", !on);
  el("btn-crop-reset").classList.toggle("hidden", !on);
  el("btn-crop-cancel").classList.toggle("hidden", !on);
  if (on) {
    rect = { x0: 0.05, y0: 0.05, x1: 0.95, y1: 0.95 };
    renderRect();
  }
}

/** pointerFractions(e) — pointer position as image fractions, clamped to 0–1. */
function pointerFractions(e) {
  const box = el("preview-frame").getBoundingClientRect();
  const fx = (e.clientX - box.left) / box.width;
  const fy = (e.clientY - box.top) / box.height;
  return {
    fx: Math.min(1, Math.max(0, fx)),
    fy: Math.min(1, Math.max(0, fy)),
  };
}

/** onPointerDown — start a move (rect body) or resize (handle) gesture. */
function onPointerDown(e) {
  if (!cropMode) return;
  const handle = e.target.dataset?.handle
    ?? (e.target.id === "crop-rect" ? "move" : null);
  if (!handle) return;
  e.preventDefault();
  e.target.setPointerCapture?.(e.pointerId);
  const { fx, fy } = pointerFractions(e);
  gesture = { handle, startX: fx, startY: fy, startRect: { ...rect } };
}

/** onPointerMove — update the rect from the active gesture. */
function onPointerMove(e) {
  if (!gesture) return;
  const { fx, fy } = pointerFractions(e);
  const dx = fx - gesture.startX;
  const dy = fy - gesture.startY;
  const s = gesture.startRect;
  const h = gesture.handle;

  if (h === "move") {
    // Translate, clamped so the rect never leaves the image.
    const w = s.x1 - s.x0;
    const ht = s.y1 - s.y0;
    let nx0 = Math.min(Math.max(s.x0 + dx, 0), 1 - w);
    let ny0 = Math.min(Math.max(s.y0 + dy, 0), 1 - ht);
    rect = { x0: nx0, y0: ny0, x1: nx0 + w, y1: ny0 + ht };
  } else {
    // Resize: each compass letter moves its edge; opposite edge is the limit.
    const r = { ...s };
    if (h.includes("w")) r.x0 = Math.min(fx, s.x1 - MIN_FRAC);
    if (h.includes("e")) r.x1 = Math.max(fx, s.x0 + MIN_FRAC);
    if (h.includes("n")) r.y0 = Math.min(fy, s.y1 - MIN_FRAC);
    if (h.includes("s")) r.y1 = Math.max(fy, s.y0 + MIN_FRAC);
    rect = r;
  }
  renderRect();
}

function onPointerUp() {
  gesture = null;
}

/**
 * runReload(promise, busyText) — shared apply/reset flow: call the backend
 * (which re-runs inference on the new region), then the standard post-load
 * steps (suggest k, slice, preview) via finishLoad.
 */
async function runReload(makePromise, busyText) {
  setCropMode(false);
  setBusy(true, busyText);
  try {
    const info = await makePromise();
    await finishLoad(info);
  } catch (err) {
    showToast(`Crop failed: ${String(err?.message ?? err)}`, "error");
  } finally {
    setBusy(false);
  }
}

export function initCrop() {
  el("btn-crop").addEventListener("click", () => {
    if (state.image && !state.busy) setCropMode(true);
  });
  el("btn-crop-cancel").addEventListener("click", () => setCropMode(false));
  el("btn-crop-apply").addEventListener("click", () => {
    if (state.busy) return;
    runReload(() => apiCropImage({ ...rect }), "Cropping…");
  });
  el("btn-crop-reset").addEventListener("click", () => {
    if (state.busy) return;
    runReload(() => apiResetCrop(), "Restoring full image…");
  });

  const overlay = el("crop-overlay");
  overlay.addEventListener("pointerdown", onPointerDown);
  overlay.addEventListener("pointermove", onPointerMove);
  overlay.addEventListener("pointerup", onPointerUp);
  overlay.addEventListener("pointercancel", onPointerUp);
}
