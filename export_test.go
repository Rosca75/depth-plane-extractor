// export_test.go — unit tests for naming, the overwrite guard, parameter
// scaling and PNG alpha round-trips. Clipboard behaviour is manual-test only
// (Phase 6 matrix) since it needs a real Windows clipboard.
package main

import (
	"image"
	"image/color"
	"image/png"
	"os"
	"path/filepath"
	"testing"
)

// TestExportFileName covers the naming scheme from BUILD.md Phase 4.2.
func TestExportFileName(t *testing.T) {
	src := filepath.Join("some", "dir", "photo.jpg")
	cases := []struct {
		planeIDs []int
		invert   bool
		format   string
		want     string
	}{
		{[]int{0}, false, "png", "photo_plane0.png"},
		{[]int{2}, false, "jpg", "photo_plane2.jpg"},
		{[]int{2, 0, 1}, false, "png", "photo_planes0-1-2.png"}, // IDs sorted
		{[]int{1}, true, "png", "photo_plane1_inv.png"},
		{[]int{0, 3}, true, "jpg", "photo_planes0-3_inv.jpg"},
	}
	for _, c := range cases {
		got := exportFileName(src, c.planeIDs, c.invert, c.format)
		if filepath.Base(got) != c.want {
			t.Errorf("exportFileName(%v, %t, %s) = %s, want %s",
				c.planeIDs, c.invert, c.format, filepath.Base(got), c.want)
		}
		if filepath.Dir(got) != filepath.Dir(src) {
			t.Errorf("export must land next to the source, got dir %s", filepath.Dir(got))
		}
	}
}

// TestCheckOverwrite: existing file without the flag → error; with the flag →
// allowed; missing file → always allowed.
func TestCheckOverwrite(t *testing.T) {
	dir := t.TempDir()
	existing := filepath.Join(dir, "exists.png")
	if err := os.WriteFile(existing, []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}

	if err := checkOverwrite(existing, false); err == nil {
		t.Error("expected an error for existing file without overwrite flag")
	}
	if err := checkOverwrite(existing, true); err != nil {
		t.Errorf("overwrite=true should allow replacing: %v", err)
	}
	if err := checkOverwrite(filepath.Join(dir, "new.png"), false); err != nil {
		t.Errorf("missing file should always be writable: %v", err)
	}
}

// TestUpscaleLabelsNearest: a 2×2 label map upscaled 2× must produce clean
// 2×2 blocks of each label — nearest-neighbour never blends categories.
func TestUpscaleLabelsNearest(t *testing.T) {
	labels := []uint8{0, 1, 2, 3} // 2×2
	out := upscaleLabelsNearest(labels, 2, 2, 4, 4)
	want := []uint8{
		0, 0, 1, 1,
		0, 0, 1, 1,
		2, 2, 3, 3,
		2, 2, 3, 3,
	}
	for i := range want {
		if out[i] != want[i] {
			t.Fatalf("upscaled[%d] = %d, want %d\nfull: %v", i, out[i], want[i], out)
		}
	}
}

// TestFullResMaskScaling: with a 2× original, an unfeathered mask must cover
// exactly the upscaled plane region — and feathering must spread ~2× as far
// as at working size, confirming σ scales with the resolution ratio.
func TestFullResMaskScaling(t *testing.T) {
	// Working size 8×4: left half plane 0, right half plane 1.
	const ww, wh = 8, 4
	labels := make([]uint8, ww*wh)
	for y := 0; y < wh; y++ {
		for x := ww / 2; x < ww; x++ {
			labels[y*ww+x] = 1
		}
	}

	// No morphology/feather: the full-res mask is the upscaled binary mask.
	req := PreviewRequest{PlaneIDs: []int{0}}
	mask := buildFullResMask(labels, ww, wh, 16, 8, req, nil)
	if len(mask) != 16*8 {
		t.Fatalf("mask length %d, want %d", len(mask), 16*8)
	}
	for y := 0; y < 8; y++ {
		for x := 0; x < 16; x++ {
			want := float32(0)
			if x < 8 {
				want = 1
			}
			if mask[y*16+x] != want {
				t.Fatalf("mask(%d,%d) = %f, want %f", x, y, mask[y*16+x], want)
			}
		}
	}

	// With feather: the working-size blur at σ=1 and the full-res blur at the
	// scaled σ=2 must produce (approximately) the same value at corresponding
	// positions — that is what "export matches preview, just sharper" means.
	reqF := PreviewRequest{PlaneIDs: []int{0}, FeatherPx: 1}
	workMask := BuildSelectionMask(labels, ww, wh, []int{0}, 0, false, 1, nil)
	fullMask := buildFullResMask(labels, ww, wh, 16, 8, reqF, nil)
	// Compare the value one working-pixel left of the edge with the value two
	// full-res pixels left of the edge (same physical position).
	wv := workMask[1*ww+(ww/2-1)]
	fv := fullMask[2*16+(8-2)]
	if diff := wv - fv; diff > 0.15 || diff < -0.15 {
		t.Errorf("scaled feather mismatch: working %f vs full-res %f", wv, fv)
	}
}

// TestPNGRoundTripPreservesAlpha: writePNGFile output decoded back must carry
// the exact alpha values that went in.
func TestPNGRoundTripPreservesAlpha(t *testing.T) {
	img := image.NewNRGBA(image.Rect(0, 0, 2, 1))
	img.SetNRGBA(0, 0, color.NRGBA{R: 10, G: 20, B: 30, A: 255})
	img.SetNRGBA(1, 0, color.NRGBA{R: 40, G: 50, B: 60, A: 0})

	path := filepath.Join(t.TempDir(), "out.png")
	size, err := writePNGFile(img, path)
	if err != nil {
		t.Fatalf("writePNGFile: %v", err)
	}
	if size <= 0 {
		t.Errorf("reported size %d, want > 0", size)
	}

	f, err := os.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	decoded, err := png.Decode(f)
	if err != nil {
		t.Fatalf("png.Decode: %v", err)
	}
	nrgba, ok := decoded.(*image.NRGBA)
	if !ok {
		// png may decode to NRGBA already; if not, convert for comparison.
		b := decoded.Bounds()
		nrgba = image.NewNRGBA(b)
		for y := b.Min.Y; y < b.Max.Y; y++ {
			for x := b.Min.X; x < b.Max.X; x++ {
				nrgba.Set(x, y, decoded.At(x, y))
			}
		}
	}
	if a := nrgba.NRGBAAt(0, 0).A; a != 255 {
		t.Errorf("opaque pixel alpha = %d, want 255", a)
	}
	if a := nrgba.NRGBAAt(1, 0).A; a != 0 {
		t.Errorf("transparent pixel alpha = %d, want 0", a)
	}
}

// TestParseHexColor: valid colours, the '#' prefix, the empty-means-white
// default, and rejection of garbage.
func TestParseHexColor(t *testing.T) {
	c, err := parseHexColor("#ff8000")
	if err != nil || c.R != 255 || c.G != 128 || c.B != 0 {
		t.Errorf("parseHexColor(#ff8000) = %+v, %v", c, err)
	}
	c, err = parseHexColor("0000FF")
	if err != nil || c.B != 255 {
		t.Errorf("parseHexColor(0000FF) = %+v, %v", c, err)
	}
	c, err = parseHexColor("")
	if err != nil || c.R != 255 || c.G != 255 || c.B != 255 {
		t.Errorf("empty colour should default to white, got %+v, %v", c, err)
	}
	if _, err = parseHexColor("nope"); err == nil {
		t.Error("expected error for invalid colour")
	}
}
