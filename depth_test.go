// depth_test.go — unit tests for preprocessing, the float-plane resampler and
// normalisation. Actual ONNX inference is guarded behind a file-existence
// check so CI (which has no model or runtime library) still passes.
package main

import (
	"image"
	"image/color"
	"math"
	"os"
	"path/filepath"
	"testing"
)

// almostEqual compares floats with a small tolerance — float32 preprocessing
// and hand-computed float64 expectations never match bit-for-bit.
func almostEqual(a, b, tol float64) bool {
	return math.Abs(a-b) <= tol
}

// TestPreprocessForModel checks the tensor maths on a solid-colour image:
// with every pixel identical, bicubic resizing is a no-op and every value in
// a channel plane must equal (v/255 - mean) / std exactly.
func TestPreprocessForModel(t *testing.T) {
	// A 2×2 image, all pixels (200, 100, 50).
	img := image.NewRGBA(image.Rect(0, 0, 2, 2))
	for y := 0; y < 2; y++ {
		for x := 0; x < 2; x++ {
			img.SetRGBA(x, y, color.RGBA{R: 200, G: 100, B: 50, A: 255})
		}
	}

	data := preprocessForModel(img)
	const planeSize = modelInputSize * modelInputSize
	if len(data) != 3*planeSize {
		t.Fatalf("tensor length = %d, want %d", len(data), 3*planeSize)
	}

	// Hand-computed expected values per channel (CLAUDE.md §6.2 constants).
	want := [3]float64{
		(200.0/255.0 - 0.485) / 0.229, // R
		(100.0/255.0 - 0.456) / 0.224, // G
		(50.0/255.0 - 0.406) / 0.225,  // B
	}
	// Sample a few positions in each plane (start, middle, end).
	for c := 0; c < 3; c++ {
		for _, idx := range []int{0, planeSize / 2, planeSize - 1} {
			got := float64(data[c*planeSize+idx])
			if !almostEqual(got, want[c], 1e-4) {
				t.Errorf("channel %d idx %d = %f, want %f", c, idx, got, want[c])
			}
		}
	}
}

// TestResizeFloatPlaneFlat: resampling a constant plane must return the same
// constant everywhere — any deviation means the kernel weights don't sum to 1.
func TestResizeFloatPlaneFlat(t *testing.T) {
	src := make([]float32, 10*8)
	for i := range src {
		src[i] = 0.42
	}
	dst := resizeFloatPlane(src, 10, 8, 23, 17)
	if len(dst) != 23*17 {
		t.Fatalf("dst length = %d, want %d", len(dst), 23*17)
	}
	for i, v := range dst {
		if !almostEqual(float64(v), 0.42, 1e-5) {
			t.Fatalf("dst[%d] = %f, want 0.42", i, v)
		}
	}
}

// TestResizeFloatPlaneIdentity: same source and destination size must be an
// exact copy (the fast path), and must not alias the input slice.
func TestResizeFloatPlaneIdentity(t *testing.T) {
	src := []float32{1, 2, 3, 4, 5, 6}
	dst := resizeFloatPlane(src, 3, 2, 3, 2)
	for i := range src {
		if dst[i] != src[i] {
			t.Fatalf("dst[%d] = %f, want %f", i, dst[i], src[i])
		}
	}
	dst[0] = 99
	if src[0] == 99 {
		t.Fatal("identity resize returned the input slice instead of a copy")
	}
}

// TestResizeFloatPlaneGradient: a horizontal linear ramp must stay monotonic
// non-decreasing after upscaling — bicubic may overshoot at hard edges but a
// straight ramp has none.
func TestResizeFloatPlaneGradient(t *testing.T) {
	const sw, sh = 8, 4
	src := make([]float32, sw*sh)
	for y := 0; y < sh; y++ {
		for x := 0; x < sw; x++ {
			src[y*sw+x] = float32(x) / float32(sw-1)
		}
	}
	dst := resizeFloatPlane(src, sw, sh, 20, 10)
	for y := 0; y < 10; y++ {
		for x := 1; x < 20; x++ {
			if dst[y*20+x] < dst[y*20+x-1]-1e-6 {
				t.Fatalf("ramp not monotonic at (%d,%d): %f < %f",
					x, y, dst[y*20+x], dst[y*20+x-1])
			}
		}
	}
}

// TestNormalizeFloatPlane checks the min-max bounds and the flat-input guard.
func TestNormalizeFloatPlane(t *testing.T) {
	p := []float32{-3, 0, 5}
	normalizeFloatPlane(p)
	if !almostEqual(float64(p[0]), 0, 1e-6) || !almostEqual(float64(p[2]), 1, 1e-6) {
		t.Errorf("normalised bounds = [%f, %f], want [0, 1]", p[0], p[2])
	}
	if !almostEqual(float64(p[1]), 3.0/8.0, 1e-6) {
		t.Errorf("mid value = %f, want 0.375", p[1])
	}

	// Flat input: the +1e-8 guard must prevent division by zero — everything
	// becomes 0, nothing becomes NaN.
	flat := []float32{7, 7, 7}
	normalizeFloatPlane(flat)
	for i, v := range flat {
		if v != 0 || math.IsNaN(float64(v)) {
			t.Errorf("flat[%d] = %f, want 0", i, v)
		}
	}
}

// TestApplyOrientation exercises all eight EXIF orientations on an asymmetric
// 2×1 image (red pixel left, blue pixel right) so any wrong transform is
// visible in the pixel positions.
func TestApplyOrientation(t *testing.T) {
	red := color.RGBA{R: 255, A: 255}
	blue := color.RGBA{B: 255, A: 255}
	base := func() *image.RGBA {
		img := image.NewRGBA(image.Rect(0, 0, 2, 1))
		img.SetRGBA(0, 0, red)
		img.SetRGBA(1, 0, blue)
		return img
	}

	// For each orientation: expected size and where the red pixel ends up.
	cases := []struct {
		orientation int
		w, h        int
		redX, redY  int
	}{
		{1, 2, 1, 0, 0}, // normal — unchanged
		{2, 2, 1, 1, 0}, // horizontal mirror
		{3, 2, 1, 1, 0}, // 180° rotation
		{4, 2, 1, 0, 0}, // vertical mirror (1-pixel-high: only x stays)
		{5, 1, 2, 0, 0}, // transpose
		{6, 1, 2, 0, 0}, // 90° CW: left column becomes top row
		{7, 1, 2, 0, 1}, // transverse
		{8, 1, 2, 0, 1}, // 90° CCW: left column becomes bottom row
	}
	for _, c := range cases {
		out := applyOrientation(base(), c.orientation)
		if out.Bounds().Dx() != c.w || out.Bounds().Dy() != c.h {
			t.Errorf("orientation %d: size %dx%d, want %dx%d",
				c.orientation, out.Bounds().Dx(), out.Bounds().Dy(), c.w, c.h)
			continue
		}
		if got := out.RGBAAt(c.redX, c.redY); got != red {
			t.Errorf("orientation %d: pixel at (%d,%d) = %v, want red",
				c.orientation, c.redX, c.redY, got)
		}
	}
}

// TestMakeWorkingCopy: oversized images shrink to ≤ 2048 on the longest edge
// with the aspect ratio preserved; small images pass through untouched.
func TestMakeWorkingCopy(t *testing.T) {
	big := image.NewRGBA(image.Rect(0, 0, 4096, 2048))
	small := makeWorkingCopy(big)
	if small.Bounds().Dx() != 2048 || small.Bounds().Dy() != 1024 {
		t.Errorf("working copy = %dx%d, want 2048x1024",
			small.Bounds().Dx(), small.Bounds().Dy())
	}

	tiny := image.NewRGBA(image.Rect(0, 0, 640, 480))
	if got := makeWorkingCopy(tiny); got != tiny {
		t.Error("small image should be returned unchanged")
	}
}

// TestInferRealModel runs true end-to-end inference, but ONLY when the model
// and the ONNX Runtime library are present next to the repo (a developer
// machine per models/README.md). CI has neither, so the test skips there.
func TestInferRealModel(t *testing.T) {
	if testing.Short() {
		t.Skip("skipping inference test in -short mode")
	}
	modelPath := filepath.Join("models", modelFileName)
	dllPath := onnxRuntimeLibraryName()
	if _, err := os.Stat(modelPath); err != nil {
		t.Skipf("model not present (%s) — see models/README.md", modelPath)
	}
	if _, err := os.Stat(dllPath); err != nil {
		t.Skipf("ONNX Runtime library not present (%s)", dllPath)
	}

	engine, err := NewDepthEngine(modelPath, dllPath)
	if err != nil {
		t.Fatalf("NewDepthEngine: %v", err)
	}
	defer engine.Close()

	// A synthetic image with structure (vertical gradient) — we only assert
	// output shape and value range, not depth semantics.
	img := image.NewRGBA(image.Rect(0, 0, 320, 240))
	for y := 0; y < 240; y++ {
		for x := 0; x < 320; x++ {
			v := uint8(y)
			img.SetRGBA(x, y, color.RGBA{R: v, G: v, B: v, A: 255})
		}
	}
	depth, w, h, err := engine.Infer(img)
	if err != nil {
		t.Fatalf("Infer: %v", err)
	}
	if w != 320 || h != 240 || len(depth) != 320*240 {
		t.Fatalf("output %dx%d (%d values), want 320x240", w, h, len(depth))
	}
	for i, v := range depth {
		if v < 0 || v > 1 || math.IsNaN(float64(v)) {
			t.Fatalf("depth[%d] = %f out of [0,1]", i, v)
		}
	}
}
