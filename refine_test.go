// refine_test.go — unit tests for the include/exclude refine toolbox:
// wand region selection (contiguous, non-contiguous, tolerance, radius),
// rectangle stamping, layer application order, and undo/redo semantics.
package main

import (
	"image"
	"image/color"
	"testing"
)

// testImage builds a w×h RGBA image where every pixel is `base` except the
// pixels listed in `others` (index → colour).
func testImage(w, h int, base color.RGBA, others map[int]color.RGBA) *image.RGBA {
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			c := base
			if o, ok := others[y*w+x]; ok {
				c = o
			}
			img.SetRGBA(x, y, c)
		}
	}
	return img
}

// appWithWorking builds an App whose cache holds the given working image, as
// if an image had been loaded (without needing the ONNX engine).
func appWithWorking(img *image.RGBA) *App {
	a := NewApp()
	a.cache.working = img
	a.cache.workingWidth = img.Bounds().Dx()
	a.cache.workingHeight = img.Bounds().Dy()
	return a
}

// TestWandContiguousStopsAtColourEdge: a flood fill from a white region must
// not cross into a black region, and must not leak through it.
func TestWandContiguousStopsAtColourEdge(t *testing.T) {
	// 6×1 strip: white white BLACK white white white — click on index 0.
	white := color.RGBA{255, 255, 255, 255}
	black := color.RGBA{0, 0, 0, 255}
	img := testImage(6, 1, white, map[int]color.RGBA{2: black})
	a := appWithWorking(img)

	_, err := a.RefineApply(RefineRequest{
		Tool: "wand", Mode: "exclude", X: 0, Y: 0,
		Tolerance: 10, Contiguous: true,
	})
	if err != nil {
		t.Fatalf("RefineApply: %v", err)
	}
	layer := a.cache.refineLayer
	want := []float32{-1, -1, 0, 0, 0, 0} // stops at the black pixel
	for i := range want {
		if layer[i] != want[i] {
			t.Errorf("layer[%d] = %f, want %f", i, layer[i], want[i])
		}
	}
}

// TestWandNonContiguousMatchesEverywhere: with Contiguous off, the same click
// must select the matching colour on BOTH sides of the barrier — the logo
// use-case (item 8).
func TestWandNonContiguousMatchesEverywhere(t *testing.T) {
	white := color.RGBA{255, 255, 255, 255}
	black := color.RGBA{0, 0, 0, 255}
	img := testImage(6, 1, white, map[int]color.RGBA{2: black})
	a := appWithWorking(img)

	_, err := a.RefineApply(RefineRequest{
		Tool: "wand", Mode: "exclude", X: 0, Y: 0,
		Tolerance: 10, Contiguous: false,
	})
	if err != nil {
		t.Fatalf("RefineApply: %v", err)
	}
	layer := a.cache.refineLayer
	want := []float32{-1, -1, 0, -1, -1, -1}
	for i := range want {
		if layer[i] != want[i] {
			t.Errorf("layer[%d] = %f, want %f", i, layer[i], want[i])
		}
	}
}

// TestWandRadiusLimit: RadiusPx must cap the wand's reach around the seed.
func TestWandRadiusLimit(t *testing.T) {
	white := color.RGBA{255, 255, 255, 255}
	img := testImage(9, 1, white, nil)
	a := appWithWorking(img)

	_, err := a.RefineApply(RefineRequest{
		Tool: "wand", Mode: "include", X: 4, Y: 0,
		Tolerance: 10, RadiusPx: 2, Contiguous: true,
	})
	if err != nil {
		t.Fatalf("RefineApply: %v", err)
	}
	layer := a.cache.refineLayer
	want := []float32{0, 0, 1, 1, 1, 1, 1, 0, 0} // seed ± 2 pixels only
	for i := range want {
		if layer[i] != want[i] {
			t.Errorf("layer[%d] = %f, want %f", i, layer[i], want[i])
		}
	}
}

// TestWandToleranceGradient: on a gradient, a higher tolerance must select a
// strictly larger region than a lower one.
func TestWandToleranceGradient(t *testing.T) {
	// 11×1 gradient from black to white in steps of ~25 grey levels.
	img := image.NewRGBA(image.Rect(0, 0, 11, 1))
	for x := 0; x < 11; x++ {
		g := uint8(x * 25)
		img.SetRGBA(x, 0, color.RGBA{g, g, g, 255})
	}
	count := func(tol float64) int {
		a := appWithWorking(img)
		if _, err := a.RefineApply(RefineRequest{
			Tool: "wand", Mode: "include", X: 0, Y: 0,
			Tolerance: tol, Contiguous: true,
		}); err != nil {
			t.Fatalf("RefineApply: %v", err)
		}
		n := 0
		for _, v := range a.cache.refineLayer {
			if v == 1 {
				n++
			}
		}
		return n
	}
	low, high := count(5), count(50)
	if low >= high {
		t.Errorf("tolerance 5 selected %d px, tolerance 50 selected %d px — expected strictly more", low, high)
	}
	if low < 1 {
		t.Errorf("tolerance 5 must at least select the seed pixel, got %d", low)
	}
}

// TestRefineUndoRedo: apply two ops, undo both, redo one — the layer and the
// stack depths must track exactly.
func TestRefineUndoRedo(t *testing.T) {
	white := color.RGBA{255, 255, 255, 255}
	img := testImage(4, 1, white, nil)
	a := appWithWorking(img)

	rect := func(x0, x1 int, mode string) RefineRequest {
		return RefineRequest{Tool: "rect", Mode: mode, X0: x0, Y0: 0, X1: x1, Y1: 0}
	}
	if _, err := a.RefineApply(rect(0, 1, "include")); err != nil {
		t.Fatal(err)
	}
	st, err := a.RefineApply(rect(2, 3, "exclude"))
	if err != nil {
		t.Fatal(err)
	}
	if st.UndoDepth != 2 || st.RedoDepth != 0 {
		t.Fatalf("after 2 ops: undo=%d redo=%d, want 2/0", st.UndoDepth, st.RedoDepth)
	}

	st, _ = a.RefineUndo()
	if st.UndoDepth != 1 || st.RedoDepth != 1 {
		t.Fatalf("after undo: undo=%d redo=%d, want 1/1", st.UndoDepth, st.RedoDepth)
	}
	// Second op gone: exclude stamp on 2..3 must have vanished.
	if a.cache.refineLayer[2] != 0 || a.cache.refineLayer[3] != 0 {
		t.Errorf("undo did not remove the exclude stamp: %v", a.cache.refineLayer)
	}
	if a.cache.refineLayer[0] != 1 || a.cache.refineLayer[1] != 1 {
		t.Errorf("undo damaged the remaining include stamp: %v", a.cache.refineLayer)
	}

	st, _ = a.RefineUndo()
	if st.UndoDepth != 0 || st.RedoDepth != 2 {
		t.Fatalf("after 2nd undo: undo=%d redo=%d, want 0/2", st.UndoDepth, st.RedoDepth)
	}
	if a.cache.refineLayer != nil {
		t.Errorf("layer should be nil after undoing everything")
	}

	st, _ = a.RefineRedo()
	if st.UndoDepth != 1 || st.RedoDepth != 1 {
		t.Fatalf("after redo: undo=%d redo=%d, want 1/1", st.UndoDepth, st.RedoDepth)
	}
	if a.cache.refineLayer[0] != 1 || a.cache.refineLayer[1] != 1 {
		t.Errorf("redo did not restore the include stamp: %v", a.cache.refineLayer)
	}

	// A new action must clear the redo stack (timeline fork).
	st, _ = a.RefineApply(rect(3, 3, "include"))
	if st.RedoDepth != 0 {
		t.Errorf("new action after undo must clear redo, got %d", st.RedoDepth)
	}
}

// TestApplyRefineLayerOverridesMask: include forces masked-out pixels fully
// in, exclude forces masked-in pixels fully out, 0 leaves the mask alone.
func TestApplyRefineLayerOverridesMask(t *testing.T) {
	mask := []float32{0, 1, 0.5}
	layer := []float32{1, -1, 0}
	ApplyRefineLayer(mask, layer)
	want := []float32{1, 0, 0.5}
	for i := range want {
		if mask[i] != want[i] {
			t.Errorf("mask[%d] = %f, want %f", i, mask[i], want[i])
		}
	}
}

// TestBuildSelectionMaskWithRefine: end-to-end — refinements must override
// the plane mask before feathering.
func TestBuildSelectionMaskWithRefine(t *testing.T) {
	labels := []uint8{0, 0, 1, 1}
	refine := []float32{0, -1, 1, 0}
	m := BuildSelectionMask(labels, 4, 1, []int{0}, 0, false, 0, refine)
	want := []float32{1, 0, 1, 0} // plane 0 selected, px1 forced out, px2 forced in
	for i := range want {
		if m[i] != want[i] {
			t.Errorf("mask[%d] = %f, want %f", i, m[i], want[i])
		}
	}
}
