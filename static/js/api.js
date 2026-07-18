// api.js — THE isolation layer for all Go calls (CLAUDE.md §5).
// This is the only module allowed to touch window.go. Every function here is
// a thin wrapper around one bound Go method, returning that method's Promise.
// If the bridge ever changes shape, this is the only file to edit.

// go() resolves the bound App object lazily, with a clear error if the Wails
// runtime has not injected window.go (e.g. when opened in a plain browser).
function go() {
  const app = window.go?.main?.App;
  if (!app) throw new Error("Wails bridge not available (window.go.main.App is undefined)");
  return app;
}

/** Returns the app version string, e.g. "0.0.1". Proves the bridge works. */
export function apiGetAppVersion() {
  return go().GetAppVersion();
}

/** Opens the native file dialog; resolves to the chosen path ("" if cancelled). */
export function apiSelectImageFile() {
  return go().SelectImageFile();
}

/**
 * Loads + decodes an image and runs depth inference; resolves to ImageInfo.
 * req = { path, resizePct, recompressQuality } — the item-0 load options
 * (0 = keep as-is for both numeric fields).
 */
export function apiLoadImage(req) {
  return go().LoadImage(req);
}

/**
 * Crops the current image to a fractional rect {x0,y0,x1,y1} (0–1) and
 * re-runs the pipeline on the cropped region; resolves to ImageInfo.
 */
export function apiCropImage(rect) {
  return go().CropImage(rect);
}

/** Restores the uncropped image and re-runs the pipeline; resolves to ImageInfo. */
export function apiResetCrop() {
  return go().ResetCrop();
}

/** Slices the cached depth map into planes; resolves to SliceResult. */
export function apiSlicePlanes(req) {
  return go().SlicePlanes(req);
}

/** Suggests the best plane count; resolves to KSuggestion. */
export function apiSuggestPlaneCount() {
  return go().SuggestPlaneCount();
}

/** Renders the current selection; resolves to a base64 PNG string. */
export function apiGetPlanePreview(req) {
  return go().GetPlanePreview(req);
}

/** Exports the selection to disk; resolves to ExportResult. */
export function apiExportPlanes(req) {
  return go().ExportPlanes(req);
}

/**
 * Opens the native "Save as" dialog pre-filled with the derived export name;
 * resolves to the chosen path ("" if cancelled).
 */
export function apiSelectExportPath(req) {
  return go().SelectExportPath(req);
}

/** Copies the selection to the Windows clipboard; resolves to CopyResult. */
export function apiCopyPlanesToClipboard(req) {
  return go().CopyPlanesToClipboard(req);
}

/** Applies one refine op (wand/rect include/exclude); resolves to RefineState. */
export function apiRefineApply(op) {
  return go().RefineApply(op);
}

/** Undoes the latest refine op; resolves to RefineState. */
export function apiRefineUndo() {
  return go().RefineUndo();
}

/** Re-applies the latest undone refine op; resolves to RefineState. */
export function apiRefineRedo() {
  return go().RefineRedo();
}

/** Drops all refine ops; resolves to RefineState. */
export function apiRefineClear() {
  return go().RefineClear();
}

/** Loads smartplanedetection_default.json; resolves to Settings. */
export function apiLoadSettings() {
  return go().LoadSettings();
}

/** Saves Settings to smartplanedetection_default.json. */
export function apiSaveSettings(settings) {
  return go().SaveSettings(settings);
}

/** Reveals a file in Windows Explorer. */
export function apiOpenOutputFolder(path) {
  return go().OpenOutputFolder(path);
}

/**
 * Registers a native file-drop handler. Wails delivers the REAL filesystem
 * paths of dropped files (a plain browser drop event never has them).
 * `callback(paths)` receives an array of absolute paths.
 * window.runtime is the Wails runtime bridge — like window.go it may only be
 * touched inside this isolation layer (CLAUDE.md §5).
 */
export function apiOnFileDrop(callback) {
  const rt = window.runtime;
  if (!rt?.OnFileDrop) return; // e.g. opened in a plain browser — no drop support
  // `true` = only elements styled with --wails-drop-target accept the drop.
  rt.OnFileDrop((x, y, paths) => callback(paths), true);
}

/**
 * Subscribes to backend progress events (Wails event bus, "progress").
 * `callback({ stage, percent, message })` fires while LoadImage, ExportPlanes
 * or CopyPlanesToClipboard is running, so the UI can show a live bar.
 */
export function apiOnProgress(callback) {
  const rt = window.runtime;
  if (!rt?.EventsOn) return; // plain browser — no event bus
  rt.EventsOn("progress", callback);
}
