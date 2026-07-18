// state.js — the single source of truth for frontend state (CLAUDE.md §5).
// Every module reads and writes THIS object; no module keeps private copies
// of shared state. Wails calls live in api.js, never here.

export const state = {
  appVersion: "",        // filled at startup from GetAppVersion

  // Loaded image (null until LoadImage succeeds) — mirrors Go's ImageInfo.
  image: null,           // { path, width, height, workingWidth, workingHeight, inferenceMs }

  // Slicing result — mirrors Go's SliceResult.
  planes: [],            // [{ id, meanDepth, pixelShare }]
  selectedPlaneIds: [],  // which plane chips are toggled on
  invertSelection: false,

  // Tunables (kept in sync with the sliders; defaults match CLAUDE.md §6).
  planeCount: 0,         // 0 = auto
  featherPx: 4,
  morphKernelPx: 7,

  // Export options.
  exportFormat: "png",
  jpgBackgroundHex: "#ffffff",
  exportScalePct: 100,   // output size as % of the original (export AND copy)
  jpgQuality: 92,        // JPEG encoder quality 1–100

  // Auto-k results (filled by SuggestPlaneCount): the suggestion the user
  // can override, and the per-k silhouette scores shown under the slider.
  suggestedK: 0,
  silhouetteScores: null, // { 2: 0.68, 3: 0.70, … } or null before first run

  // Refine toolbox (item 3): active tool and its settings.
  refineTool: "",          // "" (pan/zoom) | "wand-include" | "wand-exclude" | "rect-include" | "rect-exclude"
  refineTolerance: 25,     // wand colour sensitivity 0–100
  refineRadius: 0,         // wand zone limit in working px; 0 = whole image
  refineContiguous: true,  // true = flood fill; false = match colour anywhere
  refineUndoDepth: 0,      // backend undo stack depth (drives button state)
  refineRedoDepth: 0,

  // UI flags.
  busy: false,           // true while a backend call is in flight
};
