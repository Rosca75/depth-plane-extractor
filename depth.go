// depth.go — ONNX Runtime session lifecycle, preprocessing, depth inference.
//
// RULE (CLAUDE.md §3): this is the ONLY file allowed to import
// github.com/yalue/onnxruntime_go. Keeping every ONNX call here makes a
// future swap to a different binding cheap.
//
// This file is a SKELETON — no ONNX import yet, so the project compiles
// without CGo / MinGW until BUILD.md Phase 2.
package main

import "image"

// initDepthSession will locate onnxruntime.dll and
// models/depth_anything_v2_vits.onnx next to the executable, initialise the
// ONNX Runtime environment and create the inference session. If either file
// is missing it returns an actionable error (with download URLs from
// models/README.md) — never a panic.
// TODO(BUILD.md Phase 2): implement session initialisation.
func initDepthSession() error {
	return nil
}

// runDepthInference will preprocess the working image (RGB / 255, ImageNet
// mean-std normalise, bicubic resize to 518×518), run the model, bicubic
// resize the 518×518 output back to the working size and min-max normalise
// to [0,1] (+1e-8 divisor guard). Higher value = closer to camera.
// Constants come verbatim from CLAUDE.md §6 — never re-derive them.
// TODO(BUILD.md Phase 2): implement preprocessing + inference + postprocessing.
func runDepthInference(img image.Image) ([]float32, error) {
	return nil, nil
}
