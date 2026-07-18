// planes.js — plane chips: one toggleable chip per depth plane, selection and
// invert tracked in state.js, plus the slicing call that produces the planes.

import { apiSlicePlanes } from "./api.js";
import { state } from "./state.js";
import { showToast } from "./components.js";
import { refreshPreviewNow } from "./preview.js";

/**
 * slicePlanes(k) — run stage 3 in the backend with k planes, update
 * state.planes, prune the selection to still-existing planes, re-render the
 * chips and refresh the preview. Called after image load and on every
 * plane-count change.
 */
export async function slicePlanes(k) {
  try {
    const result = await apiSlicePlanes({ planeCount: k, seed: 0 }); // seed 0 = backend default
    state.planes = result.planes;

    // Keep only selected IDs that still exist; if nothing survives, default
    // to the nearest plane (ID 0) — the most common extraction target.
    state.selectedPlaneIds = state.selectedPlaneIds.filter((id) => id < k);
    if (state.selectedPlaneIds.length === 0) {
      state.selectedPlaneIds = [0];
    }

    renderPlaneChips();
    refreshPreviewNow();
  } catch (err) {
    showToast(`Slicing failed: ${err}`, "error");
  }
}

/** depthLabel(plane) — human word for a plane's position in depth. */
function depthLabel(plane) {
  if (plane.id === 0) return "nearest";
  if (plane.id === state.planes.length - 1) return "farthest";
  return "mid";
}

/**
 * renderPlaneChips() — rebuild the chip row from state.planes. Each chip
 * shows "P1 · nearest · 23%" and toggles its plane in the selection.
 */
export function renderPlaneChips() {
  const container = document.getElementById("plane-chips");
  container.innerHTML = "";

  if (state.planes.length === 0) {
    const empty = document.createElement("span");
    empty.className = "plane-chips-empty";
    empty.textContent = "No planes yet";
    container.appendChild(empty);
    return;
  }

  for (const plane of state.planes) {
    const chip = document.createElement("button");
    chip.className = "plane-chip";
    chip.type = "button";
    const pct = Math.round(plane.pixelShare * 100);
    chip.textContent = `P${plane.id + 1} · ${depthLabel(plane)} · ${pct}%`;
    if (state.selectedPlaneIds.includes(plane.id)) {
      chip.classList.add("selected");
    }
    chip.addEventListener("click", () => togglePlane(plane.id, chip));
    container.appendChild(chip);
  }
}

/** togglePlane(id, chip) — flip one plane in/out of the selection. */
function togglePlane(id, chip) {
  if (state.selectedPlaneIds.includes(id)) {
    state.selectedPlaneIds = state.selectedPlaneIds.filter((x) => x !== id);
    chip.classList.remove("selected");
  } else {
    state.selectedPlaneIds = [...state.selectedPlaneIds, id];
    chip.classList.add("selected");
  }
  // Chip clicks are discrete events — refresh immediately, no debounce.
  refreshPreviewNow();
}

export function initPlanes() {
  // The invert checkbox flips the whole selection meaning (mask invert).
  const invert = document.getElementById("invert-selection");
  invert.addEventListener("change", () => {
    state.invertSelection = invert.checked;
    refreshPreviewNow();
  });
}
