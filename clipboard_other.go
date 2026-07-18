//go:build !windows

// clipboard_other.go — stub for non-Windows builds.
//
// The clipboard feature is Windows-only (CLAUDE.md §7.4 — it exists so a copy
// pastes into PowerPoint with transparency). This stub keeps the project
// compiling on Linux/macOS (CI build matrix, dev machines); it mirrors the
// video_windows.go / video_other.go pattern from pptx-compressor.
package main

import (
	"fmt"
	"image"
	"runtime"
)

// copyPNGToClipboard is not available off Windows — the UI surfaces this
// message if anyone ever runs a non-Windows build.
func copyPNGToClipboard(pngBytes []byte, img *image.NRGBA) error {
	return fmt.Errorf("clipboard copy is only supported on Windows (running on %s)", runtime.GOOS)
}
