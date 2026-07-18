// refine.js — the manual include/exclude toolbox (items 3 + 8) and the
// preview zoom/pan.
//
// Tools: wand (click) and box (drag) in include/exclude flavours. Wand
// sensitivity, zone radius and contiguity live in state.js and travel with
// every request. Undo/redo mirrors the backend's op stack (≥ 20 deep).
//
// Zoom/pan: the mouse wheel scales #preview-frame around the cursor with a
// CSS transform; dragging with no tool armed pans; double-click resets.
// Because every pointer→image mapping reads getBoundingClientRect() (which
// reflects CSS transforms), wand/box/crop coordinates stay correct at any
// zoom level.

import {
  apiRefineApply,
  apiRefineUndo,
  apiRefineRedo,
  apiRefineClear,
} from "./api.js";
import { state } from "./state.js";
import { showToast } from "./components.js";
import { refreshPreviewNow } from "./preview.js";

const MIN_ZOOM = 1;
const MAX_ZOOM = 12;

// View transform of #preview-frame: scale + translate (screen px).
let zoom = 1;
let panX = 0;
let panY = 0;

// Active drag gesture: null, or { kind: "pan"|"band", ... }.
let gesture = null;

function el(id) {
  return document.getElementById(id);
}

/** applyView() — write the current zoom/pan into the frame's CSS transform. */
function applyView() {
  el("preview-frame").style.transform =
    `translate(${panX}px, ${panY}px) scale(${zoom})`;
}

/** resetView() — back to 1:1, centred. */
export function resetView() {
  zoom = 1;
  panX = 0;
  panY = 0;
  applyView();
}

/**
 * pointerToWorking(e) — map a pointer event to WORKING-COPY pixel coordinates
 * (what the backend expects). getBoundingClientRect() already accounts for
 * the zoom/pan transform, so this is a plain proportional mapping.
 */
function pointerToWorking(e) {
  const box = el("preview-frame").getBoundingClientRect();
  const fx = (e.clientX - box.left) / box.width;
  const fy = (e.clientY - box.top) / box.height;
  const x = Math.round(fx * (state.image.workingWidth - 1));
  const y = Math.round(fy * (state.image.workingHeight - 1));
  return {
    x: Math.min(Math.max(x, 0), state.image.workingWidth - 1),
    y: Math.min(Math.max(y, 0), state.image.workingHeight - 1),
    fx, fy,
  };
}

/** setRefineState(st) — mirror the backend stack depths into the buttons. */
function setRefineState(st) {
  state.refineUndoDepth = st.undoDepth;
  state.refineRedoDepth = st.redoDepth;
  el("btn-refine-undo").disabled = st.undoDepth === 0;
  el("btn-refine-redo").disabled = st.redoDepth === 0;
  el("btn-refine-clear").disabled = st.undoDepth === 0 && st.redoDepth === 0;
}

/** armTool(tool) — toggle a tool button; arming a tool disarms the others. */
function armTool(tool) {
  state.refineTool = state.refineTool === tool ? "" : tool;
  for (const t of ["wand-include", "wand-exclude", "rect-include", "rect-exclude"]) {
    el(`tool-${t}`).classList.toggle("selected", state.refineTool === t);
  }
  // The preview cursor hints at what a click will do.
  el("preview-frame").style.cursor =
    state.refineTool === "" ? "grab" : "crosshair";
}

/**
 * disarmTool() — drop back to the "hand" (pan) mode: clear any armed
 * wand/box tool and abort a box drag that is mid-gesture. Bound to the Esc
 * key so the user can quickly regain the ability to move around the image.
 * Returns true if it actually changed anything (so the caller can decide
 * whether to swallow the key press).
 */
function disarmTool() {
  let changed = false;
  // Cancel an in-progress box drag so no stray rectangle is left behind.
  if (gesture && gesture.kind === "band") {
    el("refine-band").classList.add("hidden");
    gesture = null;
    changed = true;
  }
  // Clear the armed tool, which restores the "grab" cursor via armTool("").
  if (state.refineTool !== "") {
    state.refineTool = ""; // armTool toggles, so blank it first
    armTool("");
    changed = true;
  }
  return changed;
}

/** runRefine(op) — send one op, update stacks, refresh the preview. */
async function runRefine(op) {
  try {
    const st = await apiRefineApply(op);
    setRefineState(st);
    refreshPreviewNow();
  } catch (err) {
    showToast(`Refine failed: ${String(err?.message ?? err)}`, "error");
  }
}

// ---------------------------------------------------------------------------
// Pointer handling on the preview frame
// ---------------------------------------------------------------------------

function onPointerDown(e) {
  if (!state.image || state.busy) return;
  // Crop mode owns the pointer while its overlay is visible.
  if (!el("crop-overlay").classList.contains("hidden")) return;
  if (e.button !== 0) return;

  const tool = state.refineTool;
  if (tool.startsWith("wand")) {
    const { x, y } = pointerToWorking(e);
    runRefine({
      tool: "wand",
      mode: tool === "wand-include" ? "include" : "exclude",
      x, y,
      tolerance: state.refineTolerance,
      radiusPx: state.refineRadius,
      contiguous: state.refineContiguous,
    });
  } else if (tool.startsWith("rect")) {
    const start = pointerToWorking(e);
    gesture = { kind: "band", start, end: start };
    el("refine-band").classList.remove("hidden");
    renderBand();
    e.target.setPointerCapture?.(e.pointerId);
  } else {
    // No tool armed → pan.
    gesture = { kind: "pan", startX: e.clientX - panX, startY: e.clientY - panY };
    el("preview-frame").style.cursor = "grabbing";
    e.target.setPointerCapture?.(e.pointerId);
  }
  e.preventDefault();
}

function onPointerMove(e) {
  if (!gesture) return;
  if (gesture.kind === "pan") {
    panX = e.clientX - gesture.startX;
    panY = e.clientY - gesture.startY;
    applyView();
  } else if (gesture.kind === "band") {
    gesture.end = pointerToWorking(e);
    renderBand();
  }
}

function onPointerUp() {
  if (!gesture) return;
  if (gesture.kind === "band") {
    el("refine-band").classList.add("hidden");
    const { start, end } = gesture;
    // Ignore accidental clicks (a band smaller than ~3 working px).
    if (Math.abs(end.x - start.x) > 3 && Math.abs(end.y - start.y) > 3) {
      runRefine({
        tool: "rect",
        mode: state.refineTool === "rect-include" ? "include" : "exclude",
        x0: start.x, y0: start.y, x1: end.x, y1: end.y,
      });
    }
  } else if (gesture.kind === "pan") {
    el("preview-frame").style.cursor = state.refineTool === "" ? "grab" : "crosshair";
  }
  gesture = null;
}

/** renderBand() — draw the drag rectangle as % of the frame. */
function renderBand() {
  const { start, end } = gesture;
  const w = state.image.workingWidth;
  const h = state.image.workingHeight;
  const band = el("refine-band");
  band.style.left = `${(Math.min(start.x, end.x) / w) * 100}%`;
  band.style.top = `${(Math.min(start.y, end.y) / h) * 100}%`;
  band.style.width = `${(Math.abs(end.x - start.x) / w) * 100}%`;
  band.style.height = `${(Math.abs(end.y - start.y) / h) * 100}%`;
  band.classList.toggle("exclude", state.refineTool === "rect-exclude");
}

/**
 * onWheel(e) — zoom around the cursor (item 3.4). The standard formula keeps
 * the point under the cursor fixed: pan' = cursor − (cursor − pan) · z'/z.
 */
function onWheel(e) {
  if (!state.image) return;
  e.preventDefault();
  const area = el("preview-frame").parentElement.getBoundingClientRect();
  const cx = e.clientX - area.left;
  const cy = e.clientY - area.top;
  const factor = e.deltaY < 0 ? 1.2 : 1 / 1.2;
  const newZoom = Math.min(MAX_ZOOM, Math.max(MIN_ZOOM, zoom * factor));
  if (newZoom === zoom) return;
  panX = cx - ((cx - panX) * newZoom) / zoom;
  panY = cy - ((cy - panY) * newZoom) / zoom;
  zoom = newZoom;
  if (zoom === 1) {
    panX = 0;
    panY = 0;
  }
  applyView();
}

// ---------------------------------------------------------------------------
// Undo / redo / clear
// ---------------------------------------------------------------------------

async function doUndo() {
  try {
    setRefineState(await apiRefineUndo());
    refreshPreviewNow();
  } catch (err) {
    showToast(`Undo failed: ${err}`, "error");
  }
}

async function doRedo() {
  try {
    setRefineState(await apiRefineRedo());
    refreshPreviewNow();
  } catch (err) {
    showToast(`Redo failed: ${err}`, "error");
  }
}

async function doClear() {
  try {
    setRefineState(await apiRefineClear());
    refreshPreviewNow();
  } catch (err) {
    showToast(`Clear failed: ${err}`, "error");
  }
}

/** enableRefineControls() — called from settings.js once an image is loaded. */
export function enableRefineControls() {
  for (const id of [
    "tool-wand-include", "tool-wand-exclude",
    "tool-rect-include", "tool-rect-exclude",
    "refine-tolerance", "refine-radius", "refine-contiguous",
  ]) {
    el(id).disabled = false;
  }
  // New image ⇒ the backend just reset its op stacks — mirror that.
  setRefineState({ undoDepth: 0, redoDepth: 0 });
  armTool(state.refineTool === "" ? "" : state.refineTool); // refresh cursor
  resetView();
}

export function initRefine() {
  // Tool buttons.
  el("tool-wand-include").addEventListener("click", () => armTool("wand-include"));
  el("tool-wand-exclude").addEventListener("click", () => armTool("wand-exclude"));
  el("tool-rect-include").addEventListener("click", () => armTool("rect-include"));
  el("tool-rect-exclude").addEventListener("click", () => armTool("rect-exclude"));

  // Sliders + checkbox.
  const tol = el("refine-tolerance");
  tol.addEventListener("input", () => {
    state.refineTolerance = Number(tol.value);
    el("refine-tolerance-value").textContent = String(state.refineTolerance);
  });
  const radius = el("refine-radius");
  radius.addEventListener("input", () => {
    state.refineRadius = Number(radius.value);
    el("refine-radius-value").textContent =
      state.refineRadius === 0 ? "whole image" : `${state.refineRadius} px`;
  });
  const contig = el("refine-contiguous");
  contig.addEventListener("change", () => {
    state.refineContiguous = contig.checked;
  });

  // Undo / redo / clear buttons + keyboard shortcuts.
  el("btn-refine-undo").addEventListener("click", doUndo);
  el("btn-refine-redo").addEventListener("click", doRedo);
  el("btn-refine-clear").addEventListener("click", doClear);
  document.addEventListener("keydown", (e) => {
    if (!state.image || state.busy) return;
    // Esc disarms the wand/box tool and returns to the "hand" (pan) mode.
    // Guard against stealing Esc from an open modal dialog (load options,
    // confirm) — those close themselves on Esc via their own handlers.
    if (e.key === "Escape") {
      if (document.querySelector("dialog[open]")) return;
      if (disarmTool()) e.preventDefault();
      return;
    }
    if (!(e.ctrlKey || e.metaKey)) return;
    const k = e.key.toLowerCase();
    if (k === "z" && !e.shiftKey) {
      e.preventDefault();
      doUndo();
    } else if (k === "y" || (k === "z" && e.shiftKey)) {
      e.preventDefault();
      doRedo();
    }
  });

  // Pointer + wheel interactions on the preview.
  const area = document.querySelector(".preview-area");
  area.addEventListener("pointerdown", onPointerDown);
  area.addEventListener("pointermove", onPointerMove);
  area.addEventListener("pointerup", onPointerUp);
  area.addEventListener("pointercancel", onPointerUp);
  area.addEventListener("wheel", onWheel, { passive: false });
  area.addEventListener("dblclick", () => {
    if (state.image) resetView();
  });
}
