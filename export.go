// export.go — writing results to disk and to the Windows clipboard.
//
// Pipeline stage 5 at FULL resolution (preview ≠ export, CLAUDE.md §7.3):
// masks are rebuilt against the original-size depth map and the feather sigma
// scales proportionally (σ_export = σ_preview × originalWidth / workingWidth).
// This file is a SKELETON until BUILD.md Phase 5.
package main

import "image"

// composePlanes will apply the selected soft masks to the source image and
// return an RGBA image: transparent where no selected plane covers the pixel.
// TODO(BUILD.md Phase 5): implement the alpha composite.
func composePlanes(src image.Image, masks map[int][]float32, planeIDs []int, invert bool) (*image.RGBA, error) {
	return nil, nil
}

// writePNG will save an RGBA image as a transparent PNG, refusing to
// overwrite an existing file without explicit confirmation (CLAUDE.md §7.1).
// TODO(BUILD.md Phase 5): implement the PNG writer.
func writePNG(img *image.RGBA, path string) (ExportResult, error) {
	return ExportResult{}, nil
}

// writeJPG will flatten an RGBA image onto the given background colour
// (backgroundHex, e.g. "#ffffff") and save it as JPG.
// TODO(BUILD.md Phase 5): implement the JPG-on-background writer.
func writeJPG(img *image.RGBA, path string, backgroundHex string) (ExportResult, error) {
	return ExportResult{}, nil
}

// copyPNGToClipboard will place PNG bytes on the Windows clipboard using the
// REGISTERED "PNG" clipboard format so PowerPoint pastes with transparency
// (CF_DIB alone loses alpha). Implemented with golang.org/x/sys/windows
// syscalls — no cgo, no extra dependencies (CLAUDE.md §7.4).
// TODO(BUILD.md Phase 5): implement the clipboard syscalls (Windows only).
func copyPNGToClipboard(pngBytes []byte) error {
	return nil
}
