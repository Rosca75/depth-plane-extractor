// types.go — shared API types, the pipeline cache, and job state.
//
// RULE (CLAUDE.md §4): this file contains types ONLY — no logic, no methods
// with behaviour. Every field that crosses the Go ↔ JavaScript bridge carries
// a `json:"…"` tag, because Wails serialises structs to JSON and the frontend
// expects camelCase keys.
package main

import (
	"image"
	"sync"
)

// ---------------------------------------------------------------------------
// API types — returned to / received from the JavaScript frontend
// ---------------------------------------------------------------------------

// ImageInfo describes a freshly loaded image: the original file, the size of
// the downscaled working copy used for previews, and how long depth inference
// took (shown in the UI as feedback).
type ImageInfo struct {
	Path          string `json:"path"`          // absolute path of the source file
	Width         int    `json:"width"`         // original pixel width
	Height        int    `json:"height"`        // original pixel height
	WorkingWidth  int    `json:"workingWidth"`  // working-copy width (≤ 2048 px longest edge)
	WorkingHeight int    `json:"workingHeight"` // working-copy height
	InferenceMs   int64  `json:"inferenceMs"`   // depth inference duration in milliseconds
}

// LoadRequest describes how to open an image (item 0): as-is, with the
// dimensions reduced by a percentage, or re-encoded at a lower JPEG quality.
type LoadRequest struct {
	Path              string `json:"path"`              // absolute path of the file to open
	ResizePct         int    `json:"resizePct"`         // 10–99 = downscale dimensions to this %; 0/100 = keep
	RecompressQuality int    `json:"recompressQuality"` // 1–99 = JPEG re-encode in memory at this quality; 0 = keep
}

// CropRequest is a crop rectangle expressed as FRACTIONS (0–1) of the current
// image (item 1). Fractions survive every resolution difference between the
// preview the user drew on and the original the backend crops.
type CropRequest struct {
	X0 float64 `json:"x0"` // left   edge, 0–1
	Y0 float64 `json:"y0"` // top    edge, 0–1
	X1 float64 `json:"x1"` // right  edge, 0–1
	Y1 float64 `json:"y1"` // bottom edge, 0–1
}

// RefineRequest is one manual correction to the automatic plane selection
// (item 3): a magic-wand click or a rectangle, either INCLUDING pixels the
// depth slicing wrongly dropped or EXCLUDING pixels it wrongly kept.
// Coordinates are in WORKING-COPY pixels (the resolution every interactive
// stage runs at); export upscales the result like everything else.
type RefineRequest struct {
	Tool       string  `json:"tool"` // "wand" (colour-based region) or "rect"
	Mode       string  `json:"mode"` // "include" or "exclude"
	X          int     `json:"x"`    // wand: seed pixel x
	Y          int     `json:"y"`    // wand: seed pixel y
	X0         int     `json:"x0"`   // rect: corners (any order, clamped)
	Y0         int     `json:"y0"`
	X1         int     `json:"x1"`
	Y1         int     `json:"y1"`
	Tolerance  float64 `json:"tolerance"`  // wand sensitivity 0–100: how far a colour may drift from the seed
	RadiusPx   int     `json:"radiusPx"`   // wand zone limit around the seed; 0 = whole image
	Contiguous bool    `json:"contiguous"` // wand: true = flood fill from the seed; false = match the colour anywhere
}

// RefineState reports the undo/redo stack depths after a refine call, so the
// UI can enable/disable its buttons truthfully.
type RefineState struct {
	UndoDepth int `json:"undoDepth"` // how many actions can be undone
	RedoDepth int `json:"redoDepth"` // how many undone actions can be re-applied
}

// SliceRequest asks the backend to slice the cached depth map into planes.
type SliceRequest struct {
	PlaneCount int   `json:"planeCount"` // number of depth planes (k in k-means)
	Seed       int64 `json:"seed"`       // RNG seed for the reproducible subsample
}

// PlaneInfo describes one depth plane produced by slicing.
type PlaneInfo struct {
	ID         int     `json:"id"`         // 0 = nearest plane (highest depth value)
	MeanDepth  float64 `json:"meanDepth"`  // centroid depth in [0,1], 1 = closest
	PixelShare float64 `json:"pixelShare"` // fraction of image pixels in this plane
}

// SliceResult is the outcome of a SlicePlanes call.
type SliceResult struct {
	PlaneCount int         `json:"planeCount"` // the k actually used
	Planes     []PlaneInfo `json:"planes"`     // one entry per plane, nearest first
}

// KSuggestion carries the auto-detected plane count and the silhouette score
// for every candidate k, so the UI can show why a k was suggested.
type KSuggestion struct {
	BestK  int             `json:"bestK"`  // suggested plane count (user can override)
	Scores map[int]float64 `json:"scores"` // silhouette score per candidate k (2..6)
}

// PreviewRequest describes what the preview (or clipboard copy) should show.
type PreviewRequest struct {
	PlaneIDs      []int   `json:"planeIds"`      // which planes to include
	FeatherPx     float64 `json:"featherPx"`     // Gaussian feather sigma in pixels
	MorphKernelPx int     `json:"morphKernelPx"` // morphology kernel size in pixels (0 = skip)
	Invert        bool    `json:"invert"`        // true = show everything EXCEPT PlaneIDs
	BackgroundHex string  `json:"backgroundHex"` // background colour for JPG previews, e.g. "#ffffff"
}

// OutputRequest extends PreviewRequest with the options shared by BOTH output
// paths (file export and clipboard copy): the output scale. Scaling down is
// the user's lever against multi-megabyte PNGs — a 9 MB JPG source easily
// becomes a 20+ MB PNG at full resolution because PNG is lossless (item 2).
type OutputRequest struct {
	PreviewRequest     // embedded: same plane selection + feather as preview
	ScalePct       int `json:"scalePct"` // output size as % of the original (10–100; 0 = 100)
}

// ExportRequest extends OutputRequest with the on-disk output options.
type ExportRequest struct {
	OutputRequest        // embedded: plane selection + output scale
	Format        string `json:"format"`     // "png" (transparent) or "jpg" (on background)
	JpgQuality    int    `json:"jpgQuality"` // JPEG encoder quality 1–100 (0 = default 92); ignored for PNG
	OutputPath    string `json:"outputPath"` // destination file; "" = auto next to source
	Overwrite     bool   `json:"overwrite"`  // must be true to replace an existing file (§7.1)
}

// CopyResult reports what was placed on the clipboard, so the UI can show the
// size (oversized clipboard images are exactly what made PowerPoint struggle).
type CopyResult struct {
	Width    int   `json:"width"`    // copied pixel width
	Height   int   `json:"height"`   // copied pixel height
	PngBytes int64 `json:"pngBytes"` // size of the PNG placed on the clipboard
}

// ExportResult reports where the export landed and how big it is.
type ExportResult struct {
	OutputPath string `json:"outputPath"` // absolute path of the written file
	Width      int    `json:"width"`      // exported pixel width
	Height     int    `json:"height"`     // exported pixel height
	FileSize   int64  `json:"fileSize"`   // size on disk in bytes
}

// Settings mirrors smartplanedetection_default.json, loaded from / saved to
// the directory containing the executable (CLAUDE.md §7.5).
type Settings struct {
	PlaneCount       int     `json:"planeCount"`       // 0 = auto (use SuggestPlaneCount)
	FeatherPx        float64 `json:"featherPx"`        // Gaussian feather sigma, default 4
	MorphKernelPx    int     `json:"morphKernelPx"`    // morphology kernel size, default 7
	KRangeMin        int     `json:"kRangeMin"`        // auto-k sweep lower bound, default 2
	KRangeMax        int     `json:"kRangeMax"`        // auto-k sweep upper bound, default 6
	ExportFormat     string  `json:"exportFormat"`     // "png" or "jpg"
	JpgBackgroundHex string  `json:"jpgBackgroundHex"` // background colour for JPG export
	ExportScalePct   int     `json:"exportScalePct"`   // output scale % for export/copy, default 100
	JpgQuality       int     `json:"jpgQuality"`       // JPEG encoder quality 1–100, default 92
	LastDirectory    string  `json:"lastDirectory"`    // last folder an image was opened from
}

// ProgressEvent is emitted to the frontend over the Wails event bus ("progress")
// while a long operation runs, so the UI can show a live progress bar instead
// of a frozen spinner (item 4).
type ProgressEvent struct {
	Stage   string `json:"stage"`   // machine-readable stage: "load", "export", "copy"
	Percent int    `json:"percent"` // 0–100
	Message string `json:"message"` // human-readable step, e.g. "Running depth inference…"
}

// ---------------------------------------------------------------------------
// Pipeline cache — internal, never crosses the JS bridge (CLAUDE.md §3)
// ---------------------------------------------------------------------------

// pipelineCache stores the result of each pipeline stage so a stage is only
// recomputed when its own inputs change. Stage 2 (depth inference, 1–2 s) in
// particular must run exactly once per loaded image (CLAUDE.md §7.2).
//
// Fields only — the logic that fills and invalidates this cache lives in
// depth.go / slicer.go / mask.go, not here.
type pipelineCache struct {
	// mu guards every field below. Bound methods can be called concurrently
	// by the frontend, so all cache access must hold this mutex.
	mu sync.Mutex

	// --- Stage 1: decode + working copy ---
	sourcePath    string      // absolute path of the loaded image
	master        image.Image // the loaded image BEFORE any crop (EXIF-corrected, load options applied) — kept so "Reset crop" is always possible
	original      image.Image // the current image (master, possibly cropped)
	working       image.Image // downscaled copy, ≤ 2048 px longest edge
	workingWidth  int         // cached working-copy dimensions
	workingHeight int

	// --- Stage 2: depth inference (never recomputed on settings change) ---
	depth []float32 // per-pixel relative depth at working size, row-major, [0,1], 1 = near

	// --- Stage 3: k-means slicing ---
	planeCount int       // the k the label map below was computed with
	seed       int64     // RNG seed used for the subsample
	labels     []uint8   // per-pixel plane index at working size, row-major (k ≤ 12 fits a byte, and a byte per pixel keeps the full-resolution upscale at export time cheap)
	centroids  []float64 // cluster centroids, descending (plane 0 = nearest)

	// --- Stage 3.5: manual refinements (item 3) ---
	// refineOps is the ordered list of applied wand/rect corrections;
	// refineRedo holds undone ops for redo. refineLayer is the materialised
	// result at working size: +1 forces a pixel INTO the selection, −1 forces
	// it OUT, 0 leaves the plane mask alone. refineVersion bumps on every
	// change and is part of the stage-4 cache key.
	refineOps     []RefineRequest
	refineRedo    []RefineRequest
	refineLayer   []float32
	refineVersion int

	// --- Stage 4: combined selection mask ---
	// The mask is built from (planeIDs, morphKernelPx, invert, featherPx,
	// refineVersion); maskKey is a canonical string of those inputs so a
	// repeat request with identical settings reuses the cached mask instead
	// of rebuilding it.
	maskKey string
	mask    []float32 // soft selection mask at working size, row-major
}
