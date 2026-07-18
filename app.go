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

// LoadImage decodes the image described by the request, honours its EXIF
// orientation, applies the chosen load option (item 0: keep as-is, reduce
// dimensions by a percentage, or re-encode at a lower JPEG quality), builds
// the ≤ 2048 px working copy (stage 1), runs ONNX depth inference (stage 2)
// and fills the pipeline cache. A second call replaces the cache wholesale.
//
// Together with CropImage/ResetCrop this is the ONLY place stage 2 runs —
// inference happens exactly once per loaded (or re-cropped) image, never on a
// settings change (CLAUDE.md §7.2).
func (a *App) LoadImage(req LoadRequest) (ImageInfo, error) {
	// Without a working depth engine there is nothing useful we can do —
	// return the stored actionable message (download URLs and all).
	if a.engine == nil {
		if a.engineErr != nil {
			return ImageInfo{}, a.engineErr
		}
		return ImageInfo{}, fmt.Errorf("depth engine is not initialised")
	}

	// Stage 1: decode + EXIF orientation.
	a.emitProgress("load", 5, "Decoding image…")
	master, err := loadImageFile(req.Path)
	if err != nil {
		return ImageInfo{}, err
	}

	// Load option: reduce QUALITY — re-encode as JPEG at the requested
	// quality and decode again, in memory. The pixel count is unchanged (so
	// interactive speed barely moves) but fine detail and noise are gone,
	// which makes every later export/copy encode smaller and faster.
	if req.RecompressQuality >= 1 && req.RecompressQuality <= 99 {
		a.emitProgress("load", 12, "Re-encoding at reduced quality…")
		master, err = recompressJPEG(master, req.RecompressQuality)
		if err != nil {
			return ImageInfo{}, err
		}
	}

	// Load option: reduce DIMENSIONS — the real performance lever. Everything
	// downstream (working copy, masks, export) scales with this.
	if req.ResizePct >= 10 && req.ResizePct <= 99 {
		a.emitProgress("load", 18, fmt.Sprintf("Resizing to %d%%…", req.ResizePct))
		master = resizeRGBA(master, req.ResizePct)
	}

	// Fill the master + source path under lock, then run the shared
	// working-copy + inference path against the full (uncropped) image.
	a.cache.mu.Lock()
	a.cache.sourcePath = req.Path
	a.cache.master = master
	a.cache.mu.Unlock()

	return a.setImageAndInfer(master, req.Path)
}

// setImageAndInfer is the shared tail of LoadImage, CropImage and ResetCrop:
// it makes `original` the current image, rebuilds the working copy, runs
// depth inference and resets every downstream pipeline stage.
func (a *App) setImageAndInfer(original *image.RGBA, path string) (ImageInfo, error) {
	a.emitProgress("load", 25, "Preparing working copy…")
	working := makeWorkingCopy(original)

	// Stage 2: depth inference on the working copy, timed for the UI.
	// Inference is one opaque ONNX Run call, so the bar holds at 35 % with a
	// descriptive label while it runs — stage names, not fake percentages.
	a.emitProgress("load", 35, "Running depth inference…")
	start := time.Now()
	depth, w, h, err := a.engine.Infer(working)
	if err != nil {
		return ImageInfo{}, err
	}
	inferenceMs := time.Since(start).Milliseconds()
	a.emitProgress("load", 90, "Caching depth map…")

	// Replace the downstream cache under lock: a new (or re-cropped) image
	// invalidates every later stage — labels, masks and refinements.
	a.cache.mu.Lock()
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
	// Refinements refer to pixels of the PREVIOUS image/crop — drop them.
	a.resetRefineLocked()
	a.cache.mu.Unlock()

	a.emitProgress("load", 100, "Done")
	return ImageInfo{
		Path:          path,
		Width:         original.Bounds().Dx(),
		Height:        original.Bounds().Dy(),
		WorkingWidth:  w,
		WorkingHeight: h,
		InferenceMs:   inferenceMs,
	}, nil
}

// CropImage crops the CURRENT image to the given fractional rectangle
// (item 1) and re-runs the pipeline on the cropped region, so plane detection
// concentrates on exactly the zone the user cares about. Crops compose: a
// second crop applies to the already-cropped image. The pre-crop master is
// kept in the cache, so ResetCrop always restores the full photo — the source
// file itself is never touched (§7.1).
func (a *App) CropImage(req CropRequest) (ImageInfo, error) {
	a.cache.mu.Lock()
	current, _ := a.cache.original.(*image.RGBA)
	path := a.cache.sourcePath
	a.cache.mu.Unlock()
	if current == nil {
		return ImageInfo{}, fmt.Errorf("no image loaded — open an image first")
	}

	w, h := current.Bounds().Dx(), current.Bounds().Dy()
	x0, y0, x1, y1 := cropRectPixels(req, w, h)
	if x1-x0 < minCropEdge || y1-y0 < minCropEdge {
		return ImageInfo{}, fmt.Errorf("crop area too small — keep at least %d×%d pixels", minCropEdge, minCropEdge)
	}

	// Copy the sub-rectangle into a fresh, origin-anchored RGBA. SubImage
	// alone would share pixels AND keep the huge backing array alive.
	cropped := image.NewRGBA(image.Rect(0, 0, x1-x0, y1-y0))
	for y := y0; y < y1; y++ {
		srcOff := y*current.Stride + x0*4
		dstOff := (y - y0) * cropped.Stride
		copy(cropped.Pix[dstOff:dstOff+(x1-x0)*4], current.Pix[srcOff:srcOff+(x1-x0)*4])
	}

	return a.setImageAndInfer(cropped, path)
}

// ResetCrop restores the full uncropped image and re-runs the pipeline on it.
func (a *App) ResetCrop() (ImageInfo, error) {
	a.cache.mu.Lock()
	master, _ := a.cache.master.(*image.RGBA)
	path := a.cache.sourcePath
	a.cache.mu.Unlock()
	if master == nil {
		return ImageInfo{}, fmt.Errorf("no image loaded — open an image first")
	}
	return a.setImageAndInfer(master, path)
}

// minCropEdge is the smallest crop dimension we accept — below this the
// depth model input becomes meaningless upscaled mush.
const minCropEdge = 32

// cropRectPixels converts a fractional CropRequest into clamped, ordered
// pixel coordinates on a w×h image.
func cropRectPixels(req CropRequest, w, h int) (int, int, int, int) {
	clamp01 := func(v float64) float64 {
		if v < 0 {
			return 0
		}
		if v > 1 {
			return 1
		}
		return v
	}
	fx0, fx1 := clamp01(req.X0), clamp01(req.X1)
	fy0, fy1 := clamp01(req.Y0), clamp01(req.Y1)
	if fx1 < fx0 {
		fx0, fx1 = fx1, fx0
	}
	if fy1 < fy0 {
		fy0, fy1 = fy1, fy0
	}
	x0 := int(fx0*float64(w) + 0.5)
	x1 := int(fx1*float64(w) + 0.5)
	y0 := int(fy0*float64(h) + 0.5)
	y1 := int(fy1*float64(h) + 0.5)
	if x1 > w {
		x1 = w
	}
	if y1 > h {
		y1 = h
	}
	return x0, y0, x1, y1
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
// refineVersion folds the refine toolbox state in: any wand/rect/undo/redo
// bumps it, invalidating the cached mask.
func maskCacheKey(planeIDs []int, morphKernelPx int, invert bool, featherPx float64, refineVersion int) string {
	ids := append([]int(nil), planeIDs...) // copy before sorting — don't mutate the request
	sort.Ints(ids)
	return fmt.Sprintf("%v|k%d|i%t|f%.3f|r%d", ids, morphKernelPx, invert, featherPx, refineVersion)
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

	// Nothing selected, not inverted, no refinements: show the untouched
	// working image so the user always sees SOMETHING sensible. With
	// refinements present the mask is still meaningful (wand-included pixels
	// only — a legitimate way to work, item 8).
	if len(req.PlaneIDs) == 0 && !req.Invert && a.cache.refineLayer == nil {
		return encodePreviewPNG(downscaleForPreview(working))
	}
	if a.cache.labels == nil {
		return "", fmt.Errorf("planes not sliced yet — call SlicePlanes first")
	}

	// Stage 4: build (or reuse) the combined selection mask. The cache key
	// covers every input that affects the mask, so a settings change that
	// doesn't touch the mask (e.g. only the background colour) is free.
	key := maskCacheKey(req.PlaneIDs, req.MorphKernelPx, req.Invert, req.FeatherPx, a.cache.refineVersion)
	maskStart := time.Now()
	if a.cache.maskKey != key {
		a.cache.mask = BuildSelectionMask(a.cache.labels, w, h,
			req.PlaneIDs, req.MorphKernelPx, req.Invert, req.FeatherPx, a.cache.refineLayer)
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

// emitProgress publishes a ProgressEvent on the Wails event bus. The frontend
// listens on "progress" and renders a live bar (item 4). Safe to call before
// startup completed (ctx nil = silently dropped, e.g. in unit tests).
func (a *App) emitProgress(stage string, percent int, message string) {
	if a.ctx == nil {
		return
	}
	runtime.EventsEmit(a.ctx, "progress", ProgressEvent{
		Stage: stage, Percent: percent, Message: message,
	})
}

// clampScalePct normalises the output-scale request: 0 means "not set" and
// falls back to 100 %; anything else is clamped to the sane 10–100 range.
func clampScalePct(pct int) int {
	if pct == 0 {
		return 100
	}
	if pct < 10 {
		return 10
	}
	if pct > 100 {
		return 100
	}
	return pct
}

// outputSelection rebuilds the current selection at OUTPUT resolution: the
// original size scaled by req.ScalePct (100 % = original, §7.3). It returns
// the scaled source image plus the selection mask built from the upscaled
// label map with proportionally scaled parameters.
//
// Building the mask directly at the target size (instead of full resolution
// followed by a downscale) both skips a whole full-res pass and keeps the
// feather σ scaling consistent: σ_output = σ_preview × outputWidth / workingWidth.
func (a *App) outputSelection(req OutputRequest) (*image.RGBA, []float32, string, error) {
	a.cache.mu.Lock()
	defer a.cache.mu.Unlock()
	if a.cache.original == nil {
		return nil, nil, "", fmt.Errorf("no image loaded — open an image first")
	}
	if a.cache.labels == nil {
		return nil, nil, "", fmt.Errorf("planes not sliced yet — call SlicePlanes first")
	}
	if len(req.PlaneIDs) == 0 && !req.Invert && a.cache.refineLayer == nil {
		return nil, nil, "", fmt.Errorf("no planes selected — toggle at least one plane chip")
	}

	original := a.cache.original.(*image.RGBA)
	origW, origH := original.Bounds().Dx(), original.Bounds().Dy()

	// Apply the output scale (item 2): the user's lever against oversized
	// PNG exports and clipboard payloads.
	pct := clampScalePct(req.ScalePct)
	outW, outH := origW, origH
	source := original
	if pct < 100 {
		outW = origW * pct / 100
		outH = origH * pct / 100
		if outW < 1 {
			outW = 1
		}
		if outH < 1 {
			outH = 1
		}
		scaled := image.NewRGBA(image.Rect(0, 0, outW, outH))
		xdraw.CatmullRom.Scale(scaled, scaled.Bounds(), original, original.Bounds(), xdraw.Src, nil)
		source = scaled
	}

	mask := buildFullResMask(a.cache.labels, a.cache.workingWidth, a.cache.workingHeight,
		outW, outH, req.PreviewRequest, a.cache.refineLayer)
	return source, mask, a.cache.sourcePath, nil
}

// SelectExportPath opens the native "Save as" dialog (item 9), pre-filled
// with the auto-derived export name next to the source image. Returns the
// chosen path, or "" if the user cancelled (not an error). The dialog itself
// asks about replacing an existing file, so a path returned here counts as an
// explicit overwrite confirmation (§7.1).
func (a *App) SelectExportPath(req ExportRequest) (string, error) {
	a.cache.mu.Lock()
	sourcePath := a.cache.sourcePath
	a.cache.mu.Unlock()
	if sourcePath == "" {
		return "", fmt.Errorf("no image loaded — open an image first")
	}

	defaultPath := exportFileName(sourcePath, req.PlaneIDs, req.Invert, req.Format)
	filter := runtime.FileFilter{DisplayName: "PNG image (*.png)", Pattern: "*.png"}
	if req.Format == "jpg" {
		filter = runtime.FileFilter{DisplayName: "JPG image (*.jpg)", Pattern: "*.jpg;*.jpeg"}
	}
	return runtime.SaveFileDialog(a.ctx, runtime.SaveDialogOptions{
		Title:                "Export planes as…",
		DefaultDirectory:     filepath.Dir(defaultPath),
		DefaultFilename:      filepath.Base(defaultPath),
		Filters:              []runtime.FileFilter{filter},
		CanCreateDirectories: true,
	})
}

// ExportPlanes rebuilds the selected masks at output resolution (preview ≠
// export, CLAUDE.md §7.3; output scale per item 2) and writes a transparent
// PNG or a JPG on the chosen background colour.
func (a *App) ExportPlanes(req ExportRequest) (ExportResult, error) {
	if req.Format != "png" && req.Format != "jpg" {
		return ExportResult{}, fmt.Errorf("unknown export format %q (want \"png\" or \"jpg\")", req.Format)
	}

	a.emitProgress("export", 5, "Building full-resolution mask…")
	source, mask, sourcePath, err := a.outputSelection(req.OutputRequest)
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
		a.emitProgress("export", 55, "Encoding PNG…")
		size, err = writePNGFile(ApplyAlpha(source, mask), outPath)
	} else {
		bg, cerr := parseHexColor(req.BackgroundHex)
		if cerr != nil {
			return ExportResult{}, cerr
		}
		a.emitProgress("export", 55, "Encoding JPG…")
		size, err = writeJPGFile(CompositeOnColor(source, mask, bg), outPath, req.JpgQuality)
	}
	if err != nil {
		return ExportResult{}, err
	}
	a.emitProgress("export", 100, "Done")
	log.Printf("export: %s (%d bytes) in %d ms", outPath, size, time.Since(start).Milliseconds())

	return ExportResult{
		OutputPath: outPath,
		Width:      source.Bounds().Dx(),
		Height:     source.Bounds().Dy(),
		FileSize:   size,
	}, nil
}

// CopyPlanesToClipboard places a transparent PNG at output resolution on the
// Windows clipboard using the registered "PNG" clipboard format (plus a
// CF_DIBV5 fallback), so pasting into PowerPoint preserves transparency
// (CF_DIB alone would lose alpha — CLAUDE.md §7.4). The returned CopyResult
// tells the UI how big the payload was — outsized clipboard images are what
// made PowerPoint struggle (item 5), and the output scale (item 2) is the fix.
func (a *App) CopyPlanesToClipboard(req OutputRequest) (CopyResult, error) {
	a.emitProgress("copy", 5, "Building full-resolution mask…")
	source, mask, _, err := a.outputSelection(req)
	if err != nil {
		return CopyResult{}, err
	}

	// Build the transparent cut-out and its PNG encoding in memory.
	a.emitProgress("copy", 45, "Encoding PNG…")
	cutout := ApplyAlpha(source, mask)
	var buf bytes.Buffer
	if err := png.Encode(&buf, cutout); err != nil {
		return CopyResult{}, fmt.Errorf("failed to encode clipboard PNG: %w", err)
	}
	a.emitProgress("copy", 80, "Placing on the clipboard…")
	if err := copyPNGToClipboard(buf.Bytes(), cutout); err != nil {
		return CopyResult{}, err
	}
	a.emitProgress("copy", 100, "Done")
	return CopyResult{
		Width:    cutout.Bounds().Dx(),
		Height:   cutout.Bounds().Dy(),
		PngBytes: int64(buf.Len()),
	}, nil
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
