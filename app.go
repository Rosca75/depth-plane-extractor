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
}

// GetAppVersion returns the application version string shown in the UI.
// This is the one fully implemented method in the skeleton: the frontend
// calls it on load to prove the Go ↔ JavaScript bridge works end to end.
func (a *App) GetAppVersion() string {
	return appVersion
}

// SelectImageFile will open the native Windows "Open file" dialog, filtered
// to *.jpg / *.jpeg / *.png, and return the chosen path ("" if cancelled).
// TODO(BUILD.md Phase 1): implement using the Wails runtime dialog API.
func (a *App) SelectImageFile() (string, error) {
	return "", nil
}

// LoadImage will decode the image at `path`, honour its EXIF orientation,
// build the ≤ 2048 px working copy (stage 1), run ONNX depth inference
// (stage 2) and fill the pipeline cache. It returns basic metadata for the UI.
// TODO(BUILD.md Phase 2): implement stages 1–2 (decode + inference + cache).
func (a *App) LoadImage(path string) (ImageInfo, error) {
	return ImageInfo{}, nil
}

// SlicePlanes will run seeded 1-D k-means over the cached depth map
// (stage 3) and return one PlaneInfo per depth plane, nearest first.
// TODO(BUILD.md Phase 3): implement k-means slicing over the cached depth.
func (a *App) SlicePlanes(req SliceRequest) (SliceResult, error) {
	return SliceResult{}, nil
}

// SuggestPlaneCount will sweep k = 2..6 with a silhouette score over the
// cached depth subsample and return the best k as a suggestion the user can
// always override.
// TODO(BUILD.md Phase 3): implement the silhouette-score sweep.
func (a *App) SuggestPlaneCount() (KSuggestion, error) {
	return KSuggestion{}, nil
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
