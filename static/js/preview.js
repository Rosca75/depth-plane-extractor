// preview.js — the debounced preview refresh loop.
// STUB — real loop arrives with BUILD.md Phase 4 (GetPlanePreview).

/**
 * initPreview() — sets up the refresh machinery. Later: a single debounced
 * refreshPreview() that reads the selection + feather from state, calls
 * apiGetPlanePreview(), and swaps the base64 PNG into #preview-image.
 * Every settings change funnels through this one function — nothing else
 * may call apiGetPlanePreview directly.
 */
export function initPreview() {
  // TODO(BUILD.md Phase 4): implement debounced refreshPreview().
}
