// export.go — writing results to disk and preparing full-resolution output.
//
// Preview ≠ export (CLAUDE.md §7.3): the preview works on the ≤ 2048 px
// working copy, but exports must be at ORIGINAL resolution. Re-slicing a
// full-resolution depth map could diverge from what the preview showed, so
// the validated approach (BUILD.md Phase 4) is:
//
//  1. upscale the WORKING-COPY LABEL MAP to original size (nearest-neighbour —
//     labels are categories, interpolating them would invent planes),
//  2. rebuild morphology + feather at original resolution with the parameters
//     scaled by originalWidth / workingWidth.
//
// This guarantees the export matches the preview exactly, just sharper.
package main

import (
	"fmt"
	"image"
	"image/color"
	"image/jpeg"
	"image/png"
	"os"
	"path/filepath"
	"sort"
	"strings"
)

// defaultJpegQuality is the encoder quality for JPG exports when the request
// doesn't carry an explicit quality (BUILD.md Phase 4.2 default).
const defaultJpegQuality = 92

// ---------------------------------------------------------------------------
// Full-resolution mask rebuild
// ---------------------------------------------------------------------------

// upscaleLabelsNearest resizes a label map with nearest-neighbour sampling.
// Labels are plane IDs (categories) — nearest-neighbour is the only resize
// that cannot produce a label that never existed.
func upscaleLabelsNearest(labels []uint8, sw, sh, dw, dh int) []uint8 {
	out := make([]uint8, dw*dh)
	parallelFor(dh, func(y0, y1 int) {
		for y := y0; y < y1; y++ {
			// Map the destination row centre back into source coordinates.
			sy := y * sh / dh
			if sy >= sh {
				sy = sh - 1
			}
			srcRow := labels[sy*sw : (sy+1)*sw]
			dstRow := out[y*dw : (y+1)*dw]
			for x := 0; x < dw; x++ {
				sx := x * sw / dw
				if sx >= sw {
					sx = sw - 1
				}
				dstRow[x] = srcRow[sx]
			}
		}
	})
	return out
}

// upscaleFloatNearest resizes a float32 plane with nearest-neighbour sampling
// — used for the refine layer, whose values are the categories +1/0/−1
// (interpolating them would invent half-refinements).
func upscaleFloatNearest(src []float32, sw, sh, dw, dh int) []float32 {
	out := make([]float32, dw*dh)
	parallelFor(dh, func(y0, y1 int) {
		for y := y0; y < y1; y++ {
			sy := y * sh / dh
			if sy >= sh {
				sy = sh - 1
			}
			srcRow := src[sy*sw : (sy+1)*sw]
			dstRow := out[y*dw : (y+1)*dw]
			for x := 0; x < dw; x++ {
				sx := x * sw / dw
				if sx >= sw {
					sx = sw - 1
				}
				dstRow[x] = srcRow[sx]
			}
		}
	})
	return out
}

// buildFullResMask rebuilds the stage-4 selection mask at original resolution:
// upscaled labels (+ upscaled refine layer) + morphology/feather parameters
// scaled proportionally (σ_export = σ_preview × originalWidth / workingWidth,
// same for the kernel).
func buildFullResMask(labels []uint8, workW, workH, origW, origH int,
	req PreviewRequest, refine []float32) []float32 {

	fullLabels := upscaleLabelsNearest(labels, workW, workH, origW, origH)
	var fullRefine []float32
	if refine != nil {
		fullRefine = upscaleFloatNearest(refine, workW, workH, origW, origH)
	}
	scale := float64(origW) / float64(workW)
	scaledKernel := int(float64(req.MorphKernelPx)*scale + 0.5)
	scaledFeather := req.FeatherPx * scale
	return BuildSelectionMask(fullLabels, origW, origH,
		req.PlaneIDs, scaledKernel, req.Invert, scaledFeather, fullRefine)
}

// ---------------------------------------------------------------------------
// Output naming (BUILD.md Phase 4.2)
// ---------------------------------------------------------------------------

// exportFileName derives the output file name from the source image and the
// selection: single plane → <name>_plane<i>, multiple → <name>_planes<i-j-k>,
// inverted selections get an extra _inv suffix. The file lands NEXT TO the
// source image (CLAUDE.md §7.1) — never overwriting it, since the extension
// suffix always differs from the source name.
func exportFileName(srcPath string, planeIDs []int, invert bool, format string) string {
	dir := filepath.Dir(srcPath)
	base := strings.TrimSuffix(filepath.Base(srcPath), filepath.Ext(srcPath))

	ids := append([]int(nil), planeIDs...)
	sort.Ints(ids)
	var sel string
	if len(ids) == 1 {
		sel = fmt.Sprintf("_plane%d", ids[0])
	} else {
		parts := make([]string, len(ids))
		for i, id := range ids {
			parts[i] = fmt.Sprintf("%d", id)
		}
		sel = "_planes" + strings.Join(parts, "-")
	}
	if invert {
		sel += "_inv"
	}

	ext := ".png"
	if format == "jpg" {
		ext = ".jpg"
	}
	return filepath.Join(dir, base+sel+ext)
}

// ---------------------------------------------------------------------------
// Colour parsing & file writers
// ---------------------------------------------------------------------------

// parseHexColor turns "#rrggbb" (case-insensitive, '#' optional) into an
// opaque NRGBA colour. An empty string means white — the sensible default
// background for a JPG.
func parseHexColor(hex string) (color.NRGBA, error) {
	s := strings.TrimPrefix(strings.TrimSpace(hex), "#")
	if s == "" {
		return color.NRGBA{R: 255, G: 255, B: 255, A: 255}, nil
	}
	if len(s) != 6 {
		return color.NRGBA{}, fmt.Errorf("invalid colour %q (want #rrggbb)", hex)
	}
	var r, g, b uint8
	if _, err := fmt.Sscanf(s, "%02x%02x%02x", &r, &g, &b); err != nil {
		return color.NRGBA{}, fmt.Errorf("invalid colour %q (want #rrggbb)", hex)
	}
	return color.NRGBA{R: r, G: g, B: b, A: 255}, nil
}

// checkOverwrite enforces the never-overwrite rule (CLAUDE.md §7.1): writing
// over an existing file requires the request's explicit overwrite flag, which
// the UI only sets after the user confirmed.
func checkOverwrite(path string, overwrite bool) error {
	if _, err := os.Stat(path); err == nil && !overwrite {
		return fmt.Errorf("file already exists: %s (confirm overwrite to replace it)", path)
	}
	return nil
}

// writePNGFile encodes a transparent NRGBA image to disk and reports the
// resulting size. The caller has already run the overwrite check.
func writePNGFile(img *image.NRGBA, path string) (int64, error) {
	f, err := os.Create(path)
	if err != nil {
		return 0, fmt.Errorf("cannot create %s: %w", path, err)
	}
	defer f.Close()
	if err := png.Encode(f, img); err != nil {
		return 0, fmt.Errorf("PNG encode failed: %w", err)
	}
	info, err := f.Stat()
	if err != nil {
		return 0, err
	}
	return info.Size(), nil
}

// writeJPGFile encodes an opaque RGBA image (already composited on its
// background colour) to disk. quality is the JPEG encoder quality 1–100;
// 0 (or out of range) falls back to the default (92).
func writeJPGFile(img *image.RGBA, path string, quality int) (int64, error) {
	if quality < 1 || quality > 100 {
		quality = defaultJpegQuality
	}
	f, err := os.Create(path)
	if err != nil {
		return 0, fmt.Errorf("cannot create %s: %w", path, err)
	}
	defer f.Close()
	if err := jpeg.Encode(f, img, &jpeg.Options{Quality: quality}); err != nil {
		return 0, fmt.Errorf("JPG encode failed: %w", err)
	}
	info, err := f.Stat()
	if err != nil {
		return 0, err
	}
	return info.Size(), nil
}
