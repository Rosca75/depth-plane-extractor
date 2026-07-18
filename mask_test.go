// mask_test.go — unit tests for mask building, morphology, feathering and the
// composite helpers.
package main

import (
	"image"
	"image/color"
	"math"
	"testing"
)

// maskFrom builds a w×h float mask from a compact 0/1 layout slice.
func maskFrom(layout []int) []float32 {
	m := make([]float32, len(layout))
	for i, v := range layout {
		m[i] = float32(v)
	}
	return m
}

// TestBuildMask: only pixels whose label is in planeIDs are set.
func TestBuildMask(t *testing.T) {
	labels := []uint8{0, 1, 2, 1, 0, 2}
	m := BuildMask(labels, 3, 2, []int{1, 2})
	want := []float32{0, 1, 1, 1, 0, 1}
	for i := range want {
		if m[i] != want[i] {
			t.Errorf("mask[%d] = %f, want %f", i, m[i], want[i])
		}
	}
}

// TestMorphOpenRemovesSpecks: a single isolated foreground pixel is smaller
// than the structuring element, so OPEN must remove it entirely.
func TestMorphOpenRemovesSpecks(t *testing.T) {
	const w, h = 21, 21
	m := make([]float32, w*h)
	m[10*w+10] = 1.0 // one lone pixel in the middle
	out := MorphOpenClose(m, w, h, 7)
	for i, v := range out {
		if v != 0 {
			t.Fatalf("speck survived open at index %d (value %f)", i, v)
		}
	}
}

// TestMorphCloseFillsPinholes: a single background pixel inside a large solid
// block is smaller than the kernel, so CLOSE must fill it.
func TestMorphCloseFillsPinholes(t *testing.T) {
	const w, h = 21, 21
	m := make([]float32, w*h)
	for i := range m {
		m[i] = 1.0
	}
	m[10*w+10] = 0.0 // pinhole in the middle
	out := MorphOpenClose(m, w, h, 7)
	if out[10*w+10] != 1.0 {
		t.Errorf("pinhole not filled: value %f", out[10*w+10])
	}
	// The solid block must survive (interior far from the pinhole intact).
	if out[5*w+5] != 1.0 {
		t.Errorf("solid area damaged at (5,5): %f", out[5*w+5])
	}
}

// TestMorphZeroKernelIsNoop: kernelPx = 0 must return the mask unchanged.
func TestMorphZeroKernelIsNoop(t *testing.T) {
	m := maskFrom([]int{1, 0, 1, 0})
	out := MorphOpenClose(m, 2, 2, 0)
	for i := range m {
		if out[i] != m[i] {
			t.Errorf("kernel 0 changed mask[%d]: %f → %f", i, m[i], out[i])
		}
	}
}

// TestFeatherMonotonicEdge: feathering a half-plane edge must produce a
// monotonic alpha ramp across the boundary — the defining property of a
// smooth feather (no ringing, no overshoot).
func TestFeatherMonotonicEdge(t *testing.T) {
	const w, h = 64, 16
	m := make([]float32, w*h)
	for y := 0; y < h; y++ {
		for x := w / 2; x < w; x++ {
			m[y*w+x] = 1.0 // right half solid
		}
	}
	out := FeatherMask(m, w, h, 4)
	row := out[8*w : 9*w]
	for x := 1; x < w; x++ {
		if row[x] < row[x-1]-1e-6 {
			t.Fatalf("feathered edge not monotonic at x=%d: %f < %f", x, row[x], row[x-1])
		}
	}
	// The ramp must actually ramp: mid-edge value strictly between 0 and 1.
	mid := row[w/2]
	if mid <= 0.1 || mid >= 0.9 {
		t.Errorf("edge midpoint = %f, expected a soft transition", mid)
	}
}

// TestFeatherLargeSigmaMonotonic: the large-σ path (3-pass box blur
// approximation) must have the same defining property as the exact Gaussian:
// a monotonic, genuinely soft ramp across a half-plane edge.
func TestFeatherLargeSigmaMonotonic(t *testing.T) {
	const w, h = 256, 16
	m := make([]float32, w*h)
	for y := 0; y < h; y++ {
		for x := w / 2; x < w; x++ {
			m[y*w+x] = 1.0
		}
	}
	out := FeatherMask(m, w, h, 20) // radius 60 > exactGaussianMaxRadius → box path
	row := out[8*w : 9*w]
	for x := 1; x < w; x++ {
		if row[x] < row[x-1]-1e-5 {
			t.Fatalf("box-blur feather not monotonic at x=%d: %f < %f", x, row[x], row[x-1])
		}
	}
	if mid := row[w/2]; mid <= 0.3 || mid >= 0.7 {
		t.Errorf("edge midpoint = %f, expected ≈0.5", mid)
	}
}

// TestBoxBlurMatchesGaussian: at a σ near the switchover the box-blur
// approximation must track the exact Gaussian closely (Kovesi's construction
// promises a few percent) — this pins the two implementations together.
func TestBoxBlurMatchesGaussian(t *testing.T) {
	const w, h = 128, 32
	m := make([]float32, w*h)
	for y := 0; y < h; y++ {
		for x := w / 2; x < w; x++ {
			m[y*w+x] = 1.0
		}
	}
	const sigma = 5.0 // radius 15 ≤ exactGaussianMaxRadius, so both paths are valid here
	exact := FeatherMask(m, w, h, sigma)
	approx := boxBlurGaussian(m, w, h, sigma)
	for i := range exact {
		diff := float64(exact[i] - approx[i])
		if diff < 0 {
			diff = -diff
		}
		if diff > 0.05 {
			t.Fatalf("box approximation off by %f at index %d (exact %f, approx %f)",
				diff, i, exact[i], approx[i])
		}
	}
}

// TestBoxSizesForGaussianVariance: the summed variance of the chosen box
// widths must approximate σ² (variance of a box of width w is (w²−1)/12).
func TestBoxSizesForGaussianVariance(t *testing.T) {
	for _, sigma := range []float64{3, 10, 25, 50, 150} {
		sizes := boxSizesForGaussian(sigma, 3)
		var variance float64
		for _, s := range sizes {
			if s%2 == 0 || s < 1 {
				t.Fatalf("σ=%f: box size %d not odd/positive", sigma, s)
			}
			variance += float64(s*s-1) / 12.0
		}
		got := math.Sqrt(variance)
		if rel := math.Abs(got-sigma) / sigma; rel > 0.1 {
			t.Errorf("σ=%f: box construction yields effective σ=%f (%.1f%% off)",
				sigma, got, rel*100)
		}
	}
}

// TestFeatherZeroSigmaIsNoop: σ = 0 must return the input untouched.
func TestFeatherZeroSigmaIsNoop(t *testing.T) {
	m := maskFrom([]int{1, 0, 0, 1})
	out := FeatherMask(m, 2, 2, 0)
	for i := range m {
		if out[i] != m[i] {
			t.Errorf("σ=0 changed mask[%d]", i)
		}
	}
}

// TestInvertRoundTrip: invert(invert(m)) == m.
func TestInvertRoundTrip(t *testing.T) {
	m := []float32{0, 0.25, 0.5, 1}
	orig := append([]float32(nil), m...)
	InvertMask(m)
	InvertMask(m)
	for i := range m {
		if m[i] != orig[i] {
			t.Errorf("double invert changed mask[%d]: %f → %f", i, orig[i], m[i])
		}
	}
}

// TestApplyAlphaPreservesRGB: under a full mask the RGB values must pass
// through untouched and alpha must be 255; under a zero mask alpha must be 0.
func TestApplyAlphaPreservesRGB(t *testing.T) {
	img := image.NewRGBA(image.Rect(0, 0, 2, 1))
	img.SetRGBA(0, 0, color.RGBA{R: 10, G: 20, B: 30, A: 255})
	img.SetRGBA(1, 0, color.RGBA{R: 40, G: 50, B: 60, A: 255})
	out := ApplyAlpha(img, []float32{1, 0})

	p0 := out.NRGBAAt(0, 0)
	if p0.R != 10 || p0.G != 20 || p0.B != 30 || p0.A != 255 {
		t.Errorf("full-mask pixel = %+v, want RGB(10,20,30) A=255", p0)
	}
	if p1 := out.NRGBAAt(1, 0); p1.A != 0 {
		t.Errorf("zero-mask pixel alpha = %d, want 0", p1.A)
	}
}

// TestCompositeOnColor: mask 1 shows the image, mask 0 shows the background.
func TestCompositeOnColor(t *testing.T) {
	img := image.NewRGBA(image.Rect(0, 0, 2, 1))
	img.SetRGBA(0, 0, color.RGBA{R: 100, G: 100, B: 100, A: 255})
	img.SetRGBA(1, 0, color.RGBA{R: 100, G: 100, B: 100, A: 255})
	bg := color.NRGBA{R: 255, G: 0, B: 0, A: 255}
	out := CompositeOnColor(img, []float32{1, 0}, bg)

	if p := out.RGBAAt(0, 0); p.R != 100 || p.G != 100 || p.B != 100 {
		t.Errorf("mask-1 pixel = %+v, want the image colour", p)
	}
	if p := out.RGBAAt(1, 0); p.R != 255 || p.G != 0 || p.B != 0 {
		t.Errorf("mask-0 pixel = %+v, want the background colour", p)
	}
}

// TestBuildSelectionMaskInvert: with invert, the selected plane's own pixels
// end up masked OUT and everything else is kept.
func TestBuildSelectionMaskInvert(t *testing.T) {
	// 4×1 image: labels [0 0 1 1]. No morphology, no feather.
	labels := []uint8{0, 0, 1, 1}
	m := BuildSelectionMask(labels, 4, 1, []int{0}, 0, true, 0, nil)
	want := []float32{0, 0, 1, 1}
	for i := range want {
		if m[i] != want[i] {
			t.Errorf("inverted mask[%d] = %f, want %f", i, m[i], want[i])
		}
	}
}
