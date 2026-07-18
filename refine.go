// refine.go — the manual include/exclude toolbox (items 3 and 8).
//
// The automatic depth slicing is never pixel-perfect. This module lets the
// user CORRECT it: a magic-wand click selects a group of similarly coloured
// pixels (the classic flood-fill-with-tolerance from every image editor),
// a rectangle selects a zone, and each action either forces those pixels INTO
// the current selection (+1) or OUT of it (−1).
//
// Design notes (benchmarked against how Photoshop / Paint.NET / GIMP do it):
//   - The wand measures Euclidean colour distance in RGB from the SEED pixel,
//     scaled so Tolerance 0–100 spans "exact colour only" → "everything".
//   - Contiguous (default) = 4-connected flood fill from the seed; with it
//     off, the colour is matched anywhere in the image — that non-contiguous
//     mode is what extracts a logo from its background in one click (item 8):
//     select ALL planes, then wand-exclude the background colour.
//   - RadiusPx limits the wand's reach around the seed ("apply on x pixels
//     around the target point"); 0 means no limit.
//   - Undo/redo is an operation list + replay: each op is cheap to recompute,
//     so undo simply pops the list and rebuilds the layer from scratch. The
//     history holds up to 100 actions (the requirement is ≥ 20).
//
// Everything runs at WORKING-COPY resolution; export upscales the refine
// layer nearest-neighbour exactly like the label map.
package main

import (
	"fmt"
	"image"
)

// maxRefineOps caps the undo history. Oldest ops are squashed away when the
// list overflows — they stay applied, they just can no longer be undone.
const maxRefineOps = 100

// refineStateLocked builds the RefineState answer. Caller holds cache.mu.
func (a *App) refineStateLocked() RefineState {
	return RefineState{
		UndoDepth: len(a.cache.refineOps),
		RedoDepth: len(a.cache.refineRedo),
	}
}

// RefineApply validates and applies one wand/rect correction, pushes it onto
// the undo stack and clears the redo stack (a new action always forks the
// timeline — standard undo semantics).
func (a *App) RefineApply(op RefineRequest) (RefineState, error) {
	if op.Tool != "wand" && op.Tool != "rect" {
		return RefineState{}, fmt.Errorf("unknown refine tool %q (want \"wand\" or \"rect\")", op.Tool)
	}
	if op.Mode != "include" && op.Mode != "exclude" {
		return RefineState{}, fmt.Errorf("unknown refine mode %q (want \"include\" or \"exclude\")", op.Mode)
	}

	a.cache.mu.Lock()
	defer a.cache.mu.Unlock()
	if a.cache.working == nil {
		return RefineState{}, fmt.Errorf("no image loaded — open an image first")
	}

	if err := a.applyRefineOpLocked(op); err != nil {
		return RefineState{}, err
	}
	a.cache.refineOps = append(a.cache.refineOps, op)
	a.cache.refineRedo = nil
	// Cap the history: squash the oldest op out of the undo window.
	if len(a.cache.refineOps) > maxRefineOps {
		a.cache.refineOps = a.cache.refineOps[len(a.cache.refineOps)-maxRefineOps:]
	}
	a.bumpRefineLocked()
	return a.refineStateLocked(), nil
}

// RefineUndo takes the most recent action back (up to maxRefineOps deep).
func (a *App) RefineUndo() (RefineState, error) {
	a.cache.mu.Lock()
	defer a.cache.mu.Unlock()
	n := len(a.cache.refineOps)
	if n == 0 {
		return a.refineStateLocked(), nil // nothing to undo — not an error
	}
	last := a.cache.refineOps[n-1]
	a.cache.refineOps = a.cache.refineOps[:n-1]
	a.cache.refineRedo = append(a.cache.refineRedo, last)
	if err := a.rebuildRefineLayerLocked(); err != nil {
		return RefineState{}, err
	}
	a.bumpRefineLocked()
	return a.refineStateLocked(), nil
}

// RefineRedo re-applies the most recently undone action.
func (a *App) RefineRedo() (RefineState, error) {
	a.cache.mu.Lock()
	defer a.cache.mu.Unlock()
	n := len(a.cache.refineRedo)
	if n == 0 {
		return a.refineStateLocked(), nil // nothing to redo — not an error
	}
	op := a.cache.refineRedo[n-1]
	a.cache.refineRedo = a.cache.refineRedo[:n-1]
	if err := a.applyRefineOpLocked(op); err != nil {
		return RefineState{}, err
	}
	a.cache.refineOps = append(a.cache.refineOps, op)
	a.bumpRefineLocked()
	return a.refineStateLocked(), nil
}

// RefineClear drops every refinement (and the redo history).
func (a *App) RefineClear() (RefineState, error) {
	a.cache.mu.Lock()
	defer a.cache.mu.Unlock()
	a.cache.refineOps = nil
	a.cache.refineRedo = nil
	a.cache.refineLayer = nil
	a.bumpRefineLocked()
	return a.refineStateLocked(), nil
}

// bumpRefineLocked invalidates the stage-4 mask cache after any refine
// change. Caller holds cache.mu.
func (a *App) bumpRefineLocked() {
	a.cache.refineVersion++
	a.cache.maskKey = ""
	a.cache.mask = nil
}

// resetRefineLocked wipes all refine state — called when a new image (or
// crop) replaces the pixels the ops referred to. Caller holds cache.mu.
func (a *App) resetRefineLocked() {
	a.cache.refineOps = nil
	a.cache.refineRedo = nil
	a.cache.refineLayer = nil
	a.cache.refineVersion++
}

// applyRefineOpLocked stamps one op into the refine layer (allocating it on
// first use). Caller holds cache.mu.
func (a *App) applyRefineOpLocked(op RefineRequest) error {
	working, ok := a.cache.working.(*image.RGBA)
	if !ok {
		return fmt.Errorf("no working image available")
	}
	w, h := a.cache.workingWidth, a.cache.workingHeight
	if a.cache.refineLayer == nil {
		a.cache.refineLayer = make([]float32, w*h)
	}

	value := float32(1) // include forces pixels in…
	if op.Mode == "exclude" {
		value = -1 // …exclude forces them out
	}

	switch op.Tool {
	case "wand":
		return stampWand(a.cache.refineLayer, working, w, h, op, value)
	case "rect":
		stampRect(a.cache.refineLayer, w, h, op, value)
		return nil
	default:
		return fmt.Errorf("unknown refine tool %q", op.Tool)
	}
}

// rebuildRefineLayerLocked replays the whole op list into a fresh layer —
// the undo path. Each op is milliseconds, and undo is a discrete user action,
// so replay is simpler AND safer than trying to "reverse" overlapping stamps.
// Caller holds cache.mu.
func (a *App) rebuildRefineLayerLocked() error {
	if len(a.cache.refineOps) == 0 {
		a.cache.refineLayer = nil
		return nil
	}
	w, h := a.cache.workingWidth, a.cache.workingHeight
	a.cache.refineLayer = make([]float32, w*h)
	ops := a.cache.refineOps
	for _, op := range ops {
		if err := a.applyRefineOpLocked(op); err != nil {
			return err
		}
	}
	return nil
}

// ---------------------------------------------------------------------------
// Region computation
// ---------------------------------------------------------------------------

// maxColourDistance is the largest possible Euclidean RGB distance
// (black ↔ white): sqrt(3 · 255²). Tolerance 0–100 maps linearly onto it.
const maxColourDistance = 441.673

// colourDist2 returns the squared RGB distance between the pixel at Pix
// offset o and the seed colour (sr, sg, sb).
func colourDist2(pix []uint8, o int, sr, sg, sb int) int {
	dr := int(pix[o]) - sr
	dg := int(pix[o+1]) - sg
	db := int(pix[o+2]) - sb
	return dr*dr + dg*dg + db*db
}

// stampWand computes the magic-wand region for op and writes `value` into the
// layer at every region pixel.
func stampWand(layer []float32, img *image.RGBA, w, h int, op RefineRequest, value float32) error {
	if op.X < 0 || op.X >= w || op.Y < 0 || op.Y >= h {
		return fmt.Errorf("wand point (%d,%d) outside the image (%d×%d)", op.X, op.Y, w, h)
	}

	// Seed colour, and the squared distance threshold from the tolerance.
	so := op.Y*img.Stride + op.X*4
	sr, sg, sb := int(img.Pix[so]), int(img.Pix[so+1]), int(img.Pix[so+2])
	tol := op.Tolerance
	if tol < 0 {
		tol = 0
	}
	if tol > 100 {
		tol = 100
	}
	maxD := tol / 100.0 * maxColourDistance
	maxD2 := int(maxD*maxD + 0.5)

	r2 := op.RadiusPx * op.RadiusPx // 0 = unlimited

	// inRadius: is (x,y) within the applicable zone around the seed?
	inRadius := func(x, y int) bool {
		if op.RadiusPx <= 0 {
			return true
		}
		dx, dy := x-op.X, y-op.Y
		return dx*dx+dy*dy <= r2
	}

	if !op.Contiguous {
		// Global colour match (non-contiguous): every pixel whose colour is
		// within tolerance of the seed, wherever it is — the one-click
		// background killer for logos (item 8). Still radius-limited if set.
		for y := 0; y < h; y++ {
			row := img.Pix[y*img.Stride:]
			for x := 0; x < w; x++ {
				if inRadius(x, y) && colourDist2(row, x*4, sr, sg, sb) <= maxD2 {
					layer[y*w+x] = value
				}
			}
		}
		return nil
	}

	// Contiguous: classic 4-connected flood fill from the seed with an
	// explicit queue (recursion would blow the stack on megapixel regions).
	visited := make([]bool, w*h)
	queue := make([]int, 0, 1024)
	seedIdx := op.Y*w + op.X
	visited[seedIdx] = true
	queue = append(queue, seedIdx)

	for len(queue) > 0 {
		idx := queue[len(queue)-1]
		queue = queue[:len(queue)-1]
		x, y := idx%w, idx/w

		if !inRadius(x, y) || colourDist2(img.Pix[y*img.Stride:], x*4, sr, sg, sb) > maxD2 {
			continue // outside the zone or too different — not part of the region
		}
		layer[idx] = value

		// Enqueue the 4 neighbours.
		if x > 0 && !visited[idx-1] {
			visited[idx-1] = true
			queue = append(queue, idx-1)
		}
		if x < w-1 && !visited[idx+1] {
			visited[idx+1] = true
			queue = append(queue, idx+1)
		}
		if y > 0 && !visited[idx-w] {
			visited[idx-w] = true
			queue = append(queue, idx-w)
		}
		if y < h-1 && !visited[idx+w] {
			visited[idx+w] = true
			queue = append(queue, idx+w)
		}
	}
	return nil
}

// stampRect writes `value` into the layer over a clamped, order-normalised
// rectangle.
func stampRect(layer []float32, w, h int, op RefineRequest, value float32) {
	x0, x1 := op.X0, op.X1
	if x1 < x0 {
		x0, x1 = x1, x0
	}
	y0, y1 := op.Y0, op.Y1
	if y1 < y0 {
		y0, y1 = y1, y0
	}
	if x0 < 0 {
		x0 = 0
	}
	if y0 < 0 {
		y0 = 0
	}
	if x1 >= w {
		x1 = w - 1
	}
	if y1 >= h {
		y1 = h - 1
	}
	for y := y0; y <= y1; y++ {
		row := layer[y*w : (y+1)*w]
		for x := x0; x <= x1; x++ {
			row[x] = value
		}
	}
}

// ApplyRefineLayer merges the ±1 refine layer into a mask in place:
// clamp(mask + layer, 0, 1). +1 forces a pixel fully in, −1 fully out, and 0
// leaves the automatic mask untouched. Runs BEFORE feathering, so corrected
// edges get the same soft feather as everything else.
func ApplyRefineLayer(mask, layer []float32) {
	if layer == nil {
		return
	}
	for i, v := range layer {
		if v == 0 {
			continue
		}
		m := mask[i] + v
		if m < 0 {
			m = 0
		}
		if m > 1 {
			m = 1
		}
		mask[i] = m
	}
}
