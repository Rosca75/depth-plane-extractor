// mask.go — plane label map → soft alpha masks (pipeline stage 4).
//
// Order of operations (CLAUDE.md §6.6–6.7, BUILD.md Phase 3):
//
//	labels → binary selection mask → morphological OPEN then CLOSE
//	       → optional INVERT → Gaussian FEATHER (σ = featherPx)
//
// The feather slider is the product's key feature — it must feel continuous,
// so everything here is written to stay well inside the 150 ms budget on a
// 2048 px working copy (CLAUDE.md §8.8).
package main

import (
	"image"
	"image/color"
	"math"
)

// ---------------------------------------------------------------------------
// Stage 4a — binary selection mask
// ---------------------------------------------------------------------------

// BuildMask returns a float32 mask (row-major, w×h) that is 1.0 for every
// pixel whose label is in planeIDs and 0.0 elsewhere. Masks are float from
// the start so morphology, invert and feather all share one representation.
func BuildMask(labels []int, w, h int, planeIDs []int) []float32 {
	// A small lookup table (planeID → selected?) beats a set for k ≤ 6.
	maxID := 0
	for _, id := range planeIDs {
		if id > maxID {
			maxID = id
		}
	}
	selected := make([]bool, maxID+1)
	for _, id := range planeIDs {
		if id >= 0 {
			selected[id] = true
		}
	}

	mask := make([]float32, w*h)
	for i, lbl := range labels {
		if lbl >= 0 && lbl < len(selected) && selected[lbl] {
			mask[i] = 1.0
		}
	}
	return mask
}

// InvertMask flips a mask in place: m ← 1 − m. Called between morphology and
// feathering when the user wants everything EXCEPT the chosen planes.
func InvertMask(mask []float32) {
	for i, v := range mask {
		mask[i] = 1.0 - v
	}
}

// ---------------------------------------------------------------------------
// Stage 4b — morphology with a true elliptical (disc) structuring element
// ---------------------------------------------------------------------------
//
// CLAUDE.md §6.6 prescribes an ELLIPTICAL kernel. A disc erosion/dilation is
// not separable into two 1-D min/max passes (that would give a square
// kernel), so we use the classic distance-transform formulation instead:
//
//	dilate(M, r) = { p : distance(p, nearest foreground pixel) ≤ r }
//	erode(M, r)  = { p : distance(p, nearest background pixel) > r }
//
// With the exact Euclidean distance transform (Felzenszwalb & Huttenlocher's
// separable parabola algorithm, O(n)) this yields the EXACT circular kernel
// at any radius, faster than a naive disc filter. Morphology operates on the
// mask as binary (≥ 0.5 = foreground) — at this point in the pipeline the
// mask genuinely is binary, since feathering only happens afterwards.

// edtInf is the "infinite" seed value for the distance transform. Any value
// larger than the largest possible squared distance in the image works.
const edtInf = float64(1e20)

// dt1d computes the 1-D squared-distance lower envelope in place-ish:
// given f[i] (squared distance cost at each grid position), it returns
// d[i] = min over j of (i-j)² + f[j]. This is the core of the Felzenszwalb
// transform — it maintains the lower envelope of the parabolas rooted at
// (j, f[j]) using two work arrays (v = parabola positions, z = boundaries).
func dt1d(f, d []float64, v []int, z []float64) {
	n := len(f)
	k := 0
	v[0] = 0
	z[0] = -edtInf
	z[1] = edtInf

	for q := 1; q < n; q++ {
		// Intersection point of the parabola at q with the current
		// rightmost envelope parabola at v[k].
		s := ((f[q] + float64(q*q)) - (f[v[k]] + float64(v[k]*v[k]))) / float64(2*q-2*v[k])
		// Pop parabolas that the new one dominates entirely.
		for s <= z[k] {
			k--
			s = ((f[q] + float64(q*q)) - (f[v[k]] + float64(v[k]*v[k]))) / float64(2*q-2*v[k])
		}
		k++
		v[k] = q
		z[k] = s
		z[k+1] = edtInf
	}

	k = 0
	for q := 0; q < n; q++ {
		for z[k+1] < float64(q) {
			k++
		}
		dq := q - v[k]
		d[q] = float64(dq*dq) + f[v[k]]
	}
}

// squaredEDT returns, for every pixel, the squared Euclidean distance to the
// nearest "feature" pixel (feature[i] == true). Separable: one 1-D transform
// down every column, then one across every row.
func squaredEDT(feature []bool, w, h int) []float64 {
	dist := make([]float64, w*h)
	for i, isF := range feature {
		if isF {
			dist[i] = 0
		} else {
			dist[i] = edtInf
		}
	}

	// Shared scratch buffers sized for the longer axis.
	n := w
	if h > n {
		n = h
	}
	f := make([]float64, n)
	d := make([]float64, n)
	v := make([]int, n)
	z := make([]float64, n+1)

	// Pass 1: columns.
	for x := 0; x < w; x++ {
		for y := 0; y < h; y++ {
			f[y] = dist[y*w+x]
		}
		dt1d(f[:h], d[:h], v[:h], z[:h+1])
		for y := 0; y < h; y++ {
			dist[y*w+x] = d[y]
		}
	}
	// Pass 2: rows (operating on the column-transformed values).
	for y := 0; y < h; y++ {
		copy(f[:w], dist[y*w:(y+1)*w])
		dt1d(f[:w], d[:w], v[:w], z[:w+1])
		copy(dist[y*w:(y+1)*w], d[:w])
	}
	return dist
}

// dilateDisc grows the foreground by radius r: a pixel becomes foreground if
// any foreground pixel lies within Euclidean distance r.
func dilateDisc(mask []float32, w, h int, r float64) []float32 {
	fg := make([]bool, len(mask))
	for i, v := range mask {
		fg[i] = v >= 0.5
	}
	dist := squaredEDT(fg, w, h)
	out := make([]float32, len(mask))
	r2 := r * r
	for i, d := range dist {
		if d <= r2 {
			out[i] = 1.0
		}
	}
	return out
}

// erodeDisc shrinks the foreground by radius r: a pixel stays foreground only
// if every pixel within distance r is foreground — equivalently, if the
// nearest BACKGROUND pixel is farther than r.
func erodeDisc(mask []float32, w, h int, r float64) []float32 {
	bg := make([]bool, len(mask))
	for i, v := range mask {
		bg[i] = v < 0.5
	}
	dist := squaredEDT(bg, w, h)
	out := make([]float32, len(mask))
	r2 := r * r
	for i, d := range dist {
		if d > r2 {
			out[i] = 1.0
		}
	}
	return out
}

// MorphOpenClose applies morphological OPEN (erode→dilate: removes specks
// smaller than the kernel) followed by CLOSE (dilate→erode: fills pinholes),
// with a disc structuring element of radius kernelPx/2 (CLAUDE.md §6.6,
// default 7 px, range 0–21). kernelPx ≤ 1 is a no-op (radius would be 0).
func MorphOpenClose(mask []float32, w, h int, kernelPx int) []float32 {
	r := float64(kernelPx) / 2.0
	if r <= 0 {
		return mask
	}
	// OPEN
	m := erodeDisc(mask, w, h, r)
	m = dilateDisc(m, w, h, r)
	// CLOSE
	m = dilateDisc(m, w, h, r)
	m = erodeDisc(m, w, h, r)
	return m
}

// ---------------------------------------------------------------------------
// Stage 4c — Gaussian feather (the Photoshop-like edge control, §6.7)
// ---------------------------------------------------------------------------

// gaussianKernel builds a normalised 1-D Gaussian kernel for the given sigma.
// The radius is ceil(3σ): beyond three sigmas the Gaussian carries < 0.3 % of
// its weight, invisible in an 8-bit alpha channel.
func gaussianKernel(sigma float64) []float64 {
	radius := int(math.Ceil(3 * sigma))
	kernel := make([]float64, 2*radius+1)
	var sum float64
	for i := -radius; i <= radius; i++ {
		v := math.Exp(-float64(i*i) / (2 * sigma * sigma))
		kernel[i+radius] = v
		sum += v
	}
	for i := range kernel {
		kernel[i] /= sum // normalise so flat areas stay flat
	}
	return kernel
}

// FeatherMask blurs a mask with a Gaussian of σ = featherPx (default 4,
// range 0–50). A 2-D Gaussian is separable, so we run two 1-D passes
// (horizontal then vertical) — O(w·h·σ) instead of O(w·h·σ²). σ ≤ 0 returns
// the input untouched.
func FeatherMask(mask []float32, w, h int, featherPx float64) []float32 {
	if featherPx <= 0 {
		return mask
	}
	kernel := gaussianKernel(featherPx)
	radius := len(kernel) / 2

	// Horizontal pass. Samples beyond the edge are clamped to the border
	// pixel ("replicate"), so masks touching the frame stay solid there.
	tmp := make([]float32, len(mask))
	for y := 0; y < h; y++ {
		row := mask[y*w : (y+1)*w]
		for x := 0; x < w; x++ {
			var acc float64
			for k := -radius; k <= radius; k++ {
				sx := x + k
				if sx < 0 {
					sx = 0
				}
				if sx >= w {
					sx = w - 1
				}
				acc += kernel[k+radius] * float64(row[sx])
			}
			tmp[y*w+x] = float32(acc)
		}
	}

	// Vertical pass.
	out := make([]float32, len(mask))
	for x := 0; x < w; x++ {
		for y := 0; y < h; y++ {
			var acc float64
			for k := -radius; k <= radius; k++ {
				sy := y + k
				if sy < 0 {
					sy = 0
				}
				if sy >= h {
					sy = h - 1
				}
				acc += kernel[k+radius] * float64(tmp[sy*w+x])
			}
			out[y*w+x] = float32(acc)
		}
	}
	return out
}

// BuildSelectionMask runs the full stage-4 chain for a set of planes:
// binary mask → open/close morphology → optional invert → feather.
// This is the single entry point app.go and export.go use, so preview and
// export are guaranteed to apply the exact same operations in the same order.
func BuildSelectionMask(labels []int, w, h int, planeIDs []int,
	morphKernelPx int, invert bool, featherPx float64) []float32 {

	mask := BuildMask(labels, w, h, planeIDs)
	mask = MorphOpenClose(mask, w, h, morphKernelPx)
	if invert {
		InvertMask(mask)
	}
	return FeatherMask(mask, w, h, featherPx)
}

// ---------------------------------------------------------------------------
// Composite helpers — mask + image → output pixels
// ---------------------------------------------------------------------------

// ApplyAlpha multiplies the image's alpha channel by the mask, producing the
// transparent cut-out used for PNG export and the clipboard. The result is
// NRGBA (non-premultiplied) because that is what png.Encode expects for
// straight-alpha output.
func ApplyAlpha(img *image.RGBA, mask []float32) *image.NRGBA {
	w, h := img.Bounds().Dx(), img.Bounds().Dy()
	out := image.NewNRGBA(image.Rect(0, 0, w, h))
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			c := img.RGBAAt(x, y)
			m := mask[y*w+x]
			// Clamp: feathering can overshoot [0,1] by a rounding hair.
			if m < 0 {
				m = 0
			}
			if m > 1 {
				m = 1
			}
			out.SetNRGBA(x, y, color.NRGBA{
				R: c.R, G: c.G, B: c.B,
				A: uint8(m*255 + 0.5),
			})
		}
	}
	return out
}

// CompositeOnColor blends the masked image over a solid background colour —
// the JPG export path (JPEG has no alpha channel to preserve).
func CompositeOnColor(img *image.RGBA, mask []float32, bg color.NRGBA) *image.RGBA {
	w, h := img.Bounds().Dx(), img.Bounds().Dy()
	out := image.NewRGBA(image.Rect(0, 0, w, h))
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			c := img.RGBAAt(x, y)
			m := float64(mask[y*w+x])
			if m < 0 {
				m = 0
			}
			if m > 1 {
				m = 1
			}
			// Standard "over" blend: result = fg·m + bg·(1−m), per channel.
			out.SetRGBA(x, y, color.RGBA{
				R: uint8(float64(c.R)*m + float64(bg.R)*(1-m) + 0.5),
				G: uint8(float64(c.G)*m + float64(bg.G)*(1-m) + 0.5),
				B: uint8(float64(c.B)*m + float64(bg.B)*(1-m) + 0.5),
				A: 255,
			})
		}
	}
	return out
}

// checkerSize is the edge length of one checkerboard square in the preview —
// the familiar "transparent" pattern from image editors.
const checkerSize = 12

// CompositeOnCheckerboard blends the masked image over a light-grey
// checkerboard, used ONLY for the interactive preview (never for export).
func CompositeOnCheckerboard(img *image.RGBA, mask []float32) *image.RGBA {
	w, h := img.Bounds().Dx(), img.Bounds().Dy()
	light := color.RGBA{R: 232, G: 232, B: 232, A: 255}
	dark := color.RGBA{R: 200, G: 200, B: 200, A: 255}
	out := image.NewRGBA(image.Rect(0, 0, w, h))
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			c := img.RGBAAt(x, y)
			m := float64(mask[y*w+x])
			if m < 0 {
				m = 0
			}
			if m > 1 {
				m = 1
			}
			// Which checker square are we in? Alternate light/dark.
			bg := light
			if (x/checkerSize+y/checkerSize)%2 == 1 {
				bg = dark
			}
			out.SetRGBA(x, y, color.RGBA{
				R: uint8(float64(c.R)*m + float64(bg.R)*(1-m) + 0.5),
				G: uint8(float64(c.G)*m + float64(bg.G)*(1-m) + 0.5),
				B: uint8(float64(c.B)*m + float64(bg.B)*(1-m) + 0.5),
				A: 255,
			})
		}
	}
	return out
}
