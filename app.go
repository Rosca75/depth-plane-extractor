// app.go — the App struct and every method exposed to the JavaScript frontend.
//
// Wails "binds" this struct: every exported (capitalised) method becomes a
// JavaScript function under window.go.main.App.*, returning a Promise. The
// frontend never talks to Go any other way (no HTTP, no ports — see CLAUDE.md §3).
//
// This file is a SKELETON. Every method except GetAppVersion is a stub that
// returns a zero value; real implementations arrive in the BUILD.md phases
// referenced in each TODO comment.
package main

import (
	"bytes"
	"context"
	"encoding/base64"
	"fmt"
	"image"
	"image/png"
	"log"
	"os"
	"os/exec"
	"path/filepath"
	goruntime "runtime"
	"sort"
	"time"

	"github.com/wailsapp/wails/v2/pkg/runtime"
	xdraw "golang.org/x/image/draw"
)

// appVersion is the single version constant, displayed in the UI top bar.
const appVersion = "0.0.1"

// App is the application backend. It holds the Wails context (needed for
// native dialogs, window control, etc.) and the pipeline cache defined in
// types.go. One instance is created in main.go and bound to the frontend.
type App struct {
	// ctx is the Wails runtime context, stored at startup. Runtime helpers
	// (e.g. the native file-open dialog) require it as their first argument.
	ctx context.Context

	// cache holds the staged image-processing pipeline results so that
	// slider changes never re-run expensive stages (CLAUDE.md §3).
	cache pipelineCache

	// engine is the ONNX depth engine, created once in startup(). If creation
	// failed (missing DLL or model), engine is nil and engineErr holds the
	// actionable message the UI shows instead of crashing (CLAUDE.md §3).
	engine    *DepthEngine
	engineErr error
}

// NewApp constructs an empty App. Called exactly once from main().
func NewApp() *App {
	return &App{}
}

// startup is registered as the Wails OnStartup callback in main.go. Wails
// calls it once the runtime is ready and hands us the context we must keep
// for all later runtime calls (dialogs, events, clipboard, …).
func (a *App) startup(ctx context.Context) {
	a.ctx = ctx

	// Create the depth engine once, from files NEXT TO THE EXECUTABLE
	// (models/README.md): <exeDir>/onnxruntime.dll and
	// <exeDir>/models/depth_anything_v2_vits.onnx. A failure here is stored,
	// not fatal — LoadImage returns the actionable message to the UI.
	exeDir, err := executableDir()
	if err != nil {
		a.engineErr = err
		return
	}
	modelPath := filepath.Join(exeDir, "models", modelFileName)
	dllPath := filepath.Join(exeDir, onnxRuntimeLibraryName())
	a.engine, a.engineErr = NewDepthEngine(modelPath, dllPath)
}

// GetAppVersion returns the application version string shown in the UI.
// This is the one fully implemented method in the skeleton: the frontend
// calls it on load to prove the Go ↔ JavaScript bridge works end to end.
func (a *App) GetAppVersion() string {
	return appVersion
}

// SelectImageFile opens the native "Open file" dialog, filtered to
// *.jpg / *.jpeg / *.png, and returns the chosen path ("" if cancelled —
// cancelling is not an error, the frontend simply does nothing).
func (a *App) SelectImageFile() (string, error) {
	return runtime.OpenFileDialog(a.ctx, runtime.OpenDialogOptions{
		Title: "Open image",
		Filters: []runtime.FileFilter{
			{DisplayName: "Images (*.jpg;*.jpeg;*.png)", Pattern: "*.jpg;*.jpeg;*.png"},
		},
	})
}

// LoadImage decodes the image at `path`, honours its EXIF orientation, builds
// the ≤ 2048 px working copy (stage 1), runs ONNX depth inference (stage 2)
// and fills the pipeline cache. A second call replaces the cache wholesale.
//
// This is the ONLY place stage 2 runs — inference happens exactly once per
// loaded image, never on a settings change (CLAUDE.md §7.2).
func (a *App) LoadImage(path string) (ImageInfo, error) {
	// Without a working depth engine there is nothing useful we can do —
	// return the stored actionable message (download URLs and all).
	if a.engine == nil {
		if a.engineErr != nil {
			return ImageInfo{}, a.engineErr
		}
		return ImageInfo{}, fmt.Errorf("depth engine is not initialised")
	}

	// Stage 1: decode + EXIF orientation + working copy.
	original, err := loadImageFile(path)
	if err != nil {
		return ImageInfo{}, err
	}
	working := makeWorkingCopy(original)

	// Stage 2: depth inference on the working copy, timed for the UI.
	start := time.Now()
	depth, w, h, err := a.engine.Infer(working)
	if err != nil {
		return ImageInfo{}, err
	}
	inferenceMs := time.Since(start).Milliseconds()

	// Replace the whole cache under lock: a new image invalidates every
	// downstream stage (labels, masks) as well.
	a.cache.mu.Lock()
	a.cache.sourcePath = path
	a.cache.original = original
	a.cache.working = working
	a.cache.workingWidth = w
	a.cache.workingHeight = h
	a.cache.depth = depth
	a.cache.planeCount = 0 // stage 3 not computed yet for this image
	a.cache.labels = nil
	a.cache.centroids = nil
	a.cache.maskKey = ""
	a.cache.mask = nil
	a.cache.mu.Unlock()

	return ImageInfo{
		Path:          path,
		Width:         original.Bounds().Dx(),
		Height:        original.Bounds().Dy(),
		WorkingWidth:  w,
		WorkingHeight: h,
		InferenceMs:   inferenceMs,
	}, nil
}

// defaultSeed is the RNG seed used when the frontend doesn't request a
// specific one (SliceRequest.Seed == 0). Any fixed value works — what matters
// is that slicing the same image twice gives the same planes (§6.4).
const defaultSeed = 42

// SlicePlanes runs seeded 1-D k-means over the cached depth map (stage 3)
// and returns one PlaneInfo per depth plane, nearest first.
//
// Caching rule (CLAUDE.md §3): if the label map was already computed with the
// same planeCount and seed, it is returned from cache without re-clustering.
func (a *App) SlicePlanes(req SliceRequest) (SliceResult, error) {
	if req.Seed == 0 {
		req.Seed = defaultSeed
	}
	if req.PlaneCount < 2 || req.PlaneCount > 12 {
		return SliceResult{}, fmt.Errorf("plane count %d out of range (2–12)", req.PlaneCount)
	}

	a.cache.mu.Lock()
	defer a.cache.mu.Unlock()
	if len(a.cache.depth) == 0 {
		return SliceResult{}, fmt.Errorf("no image loaded — open an image first")
	}

	// Stage-3 cache hit: same image (cache is replaced wholesale on load),
	// same k, same seed → the existing label map is still valid.
	if a.cache.labels == nil || a.cache.planeCount != req.PlaneCount || a.cache.seed != req.Seed {
		labels, centroids, err := kMeans1D(a.cache.depth, req.PlaneCount, req.Seed)
		if err != nil {
			return SliceResult{}, err
		}
		a.cache.labels = labels
		a.cache.centroids = centroids
		a.cache.planeCount = req.PlaneCount
		a.cache.seed = req.Seed
		// New labels invalidate the stage-4 mask cache.
		a.cache.maskKey = ""
		a.cache.mask = nil
	}

	return SliceResult{
		PlaneCount: req.PlaneCount,
		Planes:     planeStats(a.cache.depth, a.cache.labels, req.PlaneCount),
	}, nil
}

// SuggestPlaneCount sweeps k = 2..6 with a silhouette score over the cached
// depth subsample and returns the best k as a SUGGESTION plus the full score
// table — the user always has the final word (§6.5).
func (a *App) SuggestPlaneCount() (KSuggestion, error) {
	a.cache.mu.Lock()
	depth := a.cache.depth
	a.cache.mu.Unlock()
	if len(depth) == 0 {
		return KSuggestion{}, fmt.Errorf("no image loaded — open an image first")
	}

	// The sweep only READS the depth map (which is immutable once cached),
	// so it runs outside the lock and never blocks a preview call.
	bestK, scores, err := silhouetteSweep(depth, 2, 6, defaultSeed)
	if err != nil {
		return KSuggestion{}, err
	}
	return KSuggestion{BestK: bestK, Scores: scores}, nil
}

// previewMaxEdge caps the preview PNG's longest edge (CLAUDE.md §3 stage 5):
// the preview <img> never needs more pixels than the window can show.
const previewMaxEdge = 1200

// maskCacheKey canonicalises the stage-4 inputs into a comparable string.
// Two requests with the same key are guaranteed to produce the same mask.
func maskCacheKey(planeIDs []int, morphKernelPx int, invert bool, featherPx float64) string {
	ids := append([]int(nil), planeIDs...) // copy before sorting — don't mutate the request
	sort.Ints(ids)
	return fmt.Sprintf("%v|k%d|i%t|f%.3f", ids, morphKernelPx, invert, featherPx)
}

// GetPlanePreview composites the currently selected planes over a transparent
// checkerboard at preview resolution (stages 4–5) and returns the result as a
// base64-encoded PNG string for the <img> in the preview zone.
func (a *App) GetPlanePreview(req PreviewRequest) (string, error) {
	a.cache.mu.Lock()
	defer a.cache.mu.Unlock()
	if a.cache.working == nil {
		return "", fmt.Errorf("no image loaded — open an image first")
	}
	working := a.cache.working.(*image.RGBA)
	w, h := a.cache.workingWidth, a.cache.workingHeight

	// Nothing selected and not inverted: show the untouched working image so
	// the user always sees SOMETHING sensible (frontend contract, BUILD.md).
	if len(req.PlaneIDs) == 0 && !req.Invert {
		return encodePreviewPNG(downscaleForPreview(working))
	}
	if a.cache.labels == nil {
		return "", fmt.Errorf("planes not sliced yet — call SlicePlanes first")
	}

	// Stage 4: build (or reuse) the combined selection mask. The cache key
	// covers every input that affects the mask, so a settings change that
	// doesn't touch the mask (e.g. only the background colour) is free.
	key := maskCacheKey(req.PlaneIDs, req.MorphKernelPx, req.Invert, req.FeatherPx)
	maskStart := time.Now()
	if a.cache.maskKey != key {
		a.cache.mask = BuildSelectionMask(a.cache.labels, w, h,
			req.PlaneIDs, req.MorphKernelPx, req.Invert, req.FeatherPx)
		a.cache.maskKey = key
	}
	maskMs := time.Since(maskStart).Milliseconds()

	// Stage 5: composite over the checkerboard and downscale for the UI.
	compositeStart := time.Now()
	composed := CompositeOnCheckerboard(working, a.cache.mask)
	preview := downscaleForPreview(composed)
	encoded, err := encodePreviewPNG(preview)
	compositeMs := time.Since(compositeStart).Milliseconds()

	// Stage timing log (BUILD.md Phase 3.6) — keeps the <150 ms performance
	// promise honest without cluttering the UI.
	log.Printf("preview: mask %d ms, composite+encode %d ms (key %s)", maskMs, compositeMs, key)
	return encoded, err
}

// downscaleForPreview shrinks an image so its longest edge is ≤ previewMaxEdge,
// using CatmullRom like every other resize in the pipeline.
func downscaleForPreview(img *image.RGBA) *image.RGBA {
	w, h := img.Bounds().Dx(), img.Bounds().Dy()
	longest := w
	if h > longest {
		longest = h
	}
	if longest <= previewMaxEdge {
		return img
	}
	scale := float64(previewMaxEdge) / float64(longest)
	nw, nh := int(float64(w)*scale+0.5), int(float64(h)*scale+0.5)
	dst := image.NewRGBA(image.Rect(0, 0, nw, nh))
	xdraw.CatmullRom.Scale(dst, dst.Bounds(), img, img.Bounds(), xdraw.Src, nil)
	return dst
}

// encodePreviewPNG turns an image into the base64 string the frontend drops
// straight into an <img src="data:image/png;base64,…">.
func encodePreviewPNG(img image.Image) (string, error) {
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		return "", fmt.Errorf("failed to encode preview PNG: %w", err)
	}
	return base64.StdEncoding.EncodeToString(buf.Bytes()), nil
}

// fullResSelection rebuilds the current selection at ORIGINAL resolution:
// it returns the full-resolution source image plus the selection mask built
// from the upscaled label map with proportionally scaled parameters (§7.3).
func (a *App) fullResSelection(req PreviewRequest) (*image.RGBA, []float32, string, error) {
	a.cache.mu.Lock()
	defer a.cache.mu.Unlock()
	if a.cache.original == nil {
		return nil, nil, "", fmt.Errorf("no image loaded — open an image first")
	}
	if a.cache.labels == nil {
		return nil, nil, "", fmt.Errorf("planes not sliced yet — call SlicePlanes first")
	}
	if len(req.PlaneIDs) == 0 && !req.Invert {
		return nil, nil, "", fmt.Errorf("no planes selected — toggle at least one plane chip")
	}

	original := a.cache.original.(*image.RGBA)
	origW, origH := original.Bounds().Dx(), original.Bounds().Dy()
	mask := buildFullResMask(a.cache.labels, a.cache.workingWidth, a.cache.workingHeight,
		origW, origH, req)
	return original, mask, a.cache.sourcePath, nil
}

// ExportPlanes rebuilds the selected masks at ORIGINAL resolution (preview ≠
// export, CLAUDE.md §7.3) and writes a transparent PNG or a JPG on the chosen
// background colour next to the source image.
func (a *App) ExportPlanes(req ExportRequest) (ExportResult, error) {
	if req.Format != "png" && req.Format != "jpg" {
		return ExportResult{}, fmt.Errorf("unknown export format %q (want \"png\" or \"jpg\")", req.Format)
	}

	original, mask, sourcePath, err := a.fullResSelection(req.PreviewRequest)
	if err != nil {
		return ExportResult{}, err
	}

	// Resolve the destination and enforce the never-overwrite rule (§7.1).
	outPath := req.OutputPath
	if outPath == "" {
		outPath = exportFileName(sourcePath, req.PlaneIDs, req.Invert, req.Format)
	}
	if err := checkOverwrite(outPath, req.Overwrite); err != nil {
		return ExportResult{}, err
	}

	start := time.Now()
	var size int64
	if req.Format == "png" {
		size, err = writePNGFile(ApplyAlpha(original, mask), outPath)
	} else {
		bg, cerr := parseHexColor(req.BackgroundHex)
		if cerr != nil {
			return ExportResult{}, cerr
		}
		size, err = writeJPGFile(CompositeOnColor(original, mask, bg), outPath)
	}
	if err != nil {
		return ExportResult{}, err
	}
	log.Printf("export: %s (%d bytes) in %d ms", outPath, size, time.Since(start).Milliseconds())

	return ExportResult{
		OutputPath: outPath,
		Width:      original.Bounds().Dx(),
		Height:     original.Bounds().Dy(),
		FileSize:   size,
	}, nil
}

// CopyPlanesToClipboard places a full-resolution transparent PNG on the
// Windows clipboard using the registered "PNG" clipboard format (plus a
// CF_DIBV5 fallback), so pasting into PowerPoint preserves transparency
// (CF_DIB alone would lose alpha — CLAUDE.md §7.4).
func (a *App) CopyPlanesToClipboard(req PreviewRequest) error {
	original, mask, _, err := a.fullResSelection(req)
	if err != nil {
		return err
	}

	// Build the transparent cut-out and its PNG encoding in memory.
	cutout := ApplyAlpha(original, mask)
	var buf bytes.Buffer
	if err := png.Encode(&buf, cutout); err != nil {
		return fmt.Errorf("failed to encode clipboard PNG: %w", err)
	}
	return copyPNGToClipboard(buf.Bytes(), cutout)
}

// LoadSettings reads smartplanedetection_default.json from the directory
// containing the executable and returns the stored settings — or the factory
// defaults when the file is missing or corrupt. A corrupt file surfaces as a
// warning in the log, never as a crash (BUILD.md Phase 6.1); the returned
// settings are always usable.
func (a *App) LoadSettings() (Settings, error) {
	s, err := loadSettingsFile()
	if err != nil {
		// Defaults still work — log the problem and hand the UI usable values.
		log.Printf("settings: %v", err)
	}
	return s, nil
}

// SaveSettings writes the given settings to smartplanedetection_default.json
// next to the executable, preserving any unknown fields already present in
// the file (CLAUDE.md §7.5).
func (a *App) SaveSettings(s Settings) error {
	return saveSettingsFile(s)
}

// OpenOutputFolder reveals the exported file in the system file manager.
// On Windows that is `explorer /select,<path>` — Explorer opens the parent
// folder with the file highlighted.
func (a *App) OpenOutputFolder(path string) error {
	if _, err := os.Stat(path); err != nil {
		return fmt.Errorf("file not found: %s", path)
	}
	switch goruntime.GOOS {
	case "windows":
		// Note: explorer exits with a non-zero code even on success, so we
		// only Start it and don't check the exit status.
		return exec.Command("explorer", "/select,"+path).Start()
	case "darwin":
		return exec.Command("open", "-R", path).Start()
	default:
		// Linux has no universal "reveal" — open the containing directory.
		return exec.Command("xdg-open", filepath.Dir(path)).Start()
	}
}
