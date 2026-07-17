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
	"context"
	"fmt"
	"path/filepath"
	"time"

	"github.com/wailsapp/wails/v2/pkg/runtime"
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
	a.cache.masks = nil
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
		a.cache.masks = nil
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

// GetPlanePreview will composite the currently selected planes over a
// transparent checkerboard at preview resolution (stages 4–5) and return the
// result as a base64-encoded PNG string for the <img> in the preview zone.
// TODO(BUILD.md Phase 4): implement mask build + preview composite.
func (a *App) GetPlanePreview(req PreviewRequest) (string, error) {
	return "", nil
}

// ExportPlanes will rebuild the selected masks at ORIGINAL resolution
// (preview ≠ export, CLAUDE.md §7.3) and write a transparent PNG or a JPG on
// the chosen background colour next to the source image.
// TODO(BUILD.md Phase 5): implement full-resolution export.
func (a *App) ExportPlanes(req ExportRequest) (ExportResult, error) {
	return ExportResult{}, nil
}

// CopyPlanesToClipboard will place a full-resolution transparent PNG on the
// Windows clipboard using the registered "PNG" clipboard format, so pasting
// into PowerPoint preserves transparency (CF_DIB alone would lose alpha).
// TODO(BUILD.md Phase 5): implement via golang.org/x/sys/windows syscalls.
func (a *App) CopyPlanesToClipboard(req PreviewRequest) error {
	return nil
}

// LoadSettings will read smartplanedetection_default.json from the directory
// containing the executable, if it exists, and return the stored settings.
// TODO(BUILD.md Phase 6): implement settings load (settings.go).
func (a *App) LoadSettings() (Settings, error) {
	return Settings{}, nil
}

// SaveSettings will write the given settings to
// smartplanedetection_default.json next to the executable, preserving any
// unknown fields already present in the file (CLAUDE.md §7.5).
// TODO(BUILD.md Phase 6): implement settings save (settings.go).
func (a *App) SaveSettings(s Settings) error {
	return nil
}

// OpenOutputFolder will reveal the exported file in Windows Explorer
// (explorer.exe /select,<path>).
// TODO(BUILD.md Phase 5): implement Explorer reveal.
func (a *App) OpenOutputFolder(path string) error {
	return nil
}
