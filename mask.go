// mask.go — plane label map → soft alpha masks.
//
// Pipeline stage 4 (CLAUDE.md §3): binary mask from the label map, cleaned
// with morphological open+close (elliptical kernel), then feathered with a
// Gaussian blur (σ = featherPx — the Photoshop-like control, key feature).
// This file is a SKELETON until BUILD.md Phase 4.
package main

// buildPlaneMask will extract the binary mask for one plane from the label
// map, apply morphological open then close with an elliptical kernel of the
// given size (default 7 px, range 0–21), and return it as float32 in [0,1].
// TODO(BUILD.md Phase 4): implement mask extraction + morphology.
func buildPlaneMask(labels []int, width, height, planeID, kernelPx int) []float32 {
	return nil
}

// featherMask will apply a Gaussian blur with sigma = featherPx (default 4,
// range 0–50) to a soft mask, producing the smooth edge falloff that makes
// cut-outs paste naturally into slides.
// TODO(BUILD.md Phase 4): implement separable Gaussian blur.
func featherMask(mask []float32, width, height int, featherPx float64) []float32 {
	return nil
}
