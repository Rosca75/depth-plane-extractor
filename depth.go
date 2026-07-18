// depth.go — ONNX Runtime session lifecycle, preprocessing, depth inference.
//
// RULE (CLAUDE.md §3): this is the ONLY file allowed to import
// github.com/yalue/onnxruntime_go. Keeping every ONNX call here makes a
// future swap to a different binding cheap.
//
// The numeric constants in this file come VERBATIM from the validated Python
// notebook (CLAUDE.md §6). Never re-derive or "improve" them.
package main

import (
	"fmt"
	"image"
	"log"
	"math"
	"os"
	"path/filepath"
	"runtime"
	"sync"

	ort "github.com/yalue/onnxruntime_go"
	xdraw "golang.org/x/image/draw"
)

// ---------------------------------------------------------------------------
// Validated constants (CLAUDE.md §6.1–6.3) — port verbatim, never re-derive
// ---------------------------------------------------------------------------

// modelInputSize is the fixed spatial size of the model input and output:
// Depth Anything V2 Small takes a 1×3×518×518 float32 NCHW tensor and returns
// a 1×518×518 float32 relative depth map (higher value = closer to camera).
const modelInputSize = 518

// ImageNet normalisation constants: after dividing by 255, each channel is
// normalised as (v - mean) / std. Order is R, G, B.
var (
	imagenetMean = [3]float32{0.485, 0.456, 0.406}
	imagenetStd  = [3]float32{0.229, 0.224, 0.225}
)

// modelFileName is the ONNX model the app ships with (models/README.md).
const modelFileName = "depth_anything_v2_vits.onnx"

// ONNX Runtime version pinning — keep these three in sync:
//   - onnxRuntimeVersion here,
//   - ONNXRUNTIME_VERSION in .github/workflows/release.yml,
//   - the version named in models/README.md.
//
// The yalue/onnxruntime_go binding is compiled against ORT_API_VERSION 26
// (see onnxruntime_c_api.h in the module), so the onnxruntime.dll placed next
// to the exe must be ONNX Runtime >= 1.26. An older DLL makes the binding's
// GetApi(26) call return NULL and initialisation fails with the otherwise
// cryptic "Error setting ORT API base: 2" — the error message below exists so
// that failure mode is never cryptic again.
const (
	onnxRuntimeVersion    = "1.27.1" // the release we pin and ship
	onnxRuntimeMinVersion = "1.26"   // minimum the binding's API version allows
)

// onnxRuntimeDownloadURL returns the official Microsoft download URL for the
// pinned ONNX Runtime Windows x64 build (the zip whose lib/onnxruntime.dll
// goes next to the exe).
func onnxRuntimeDownloadURL() string {
	return fmt.Sprintf(
		"https://github.com/microsoft/onnxruntime/releases/download/v%s/onnxruntime-win-x64-%s.zip",
		onnxRuntimeVersion, onnxRuntimeVersion)
}

// ---------------------------------------------------------------------------
// DepthEngine — owns the ONNX Runtime session
// ---------------------------------------------------------------------------

// DepthEngine wraps a single ONNX Runtime inference session for the depth
// model. It is created once at startup and reused for every image. The mutex
// serialises Run calls: an ONNX session is not safe for concurrent Run, and
// serialising here means callers never need to think about it.
type DepthEngine struct {
	mu      sync.Mutex
	session *ort.DynamicAdvancedSession // the loaded model, ready to Run
	inName  string                      // model input tensor name (read from the model file)
	outName string                      // model output tensor name
}

// onnxRuntimeLibraryName returns the platform-specific file name of the ONNX
// Runtime shared library that must sit next to the executable. The product
// targets Windows (onnxruntime.dll), but naming the Linux/macOS variants too
// lets the depth engine run in CI or on a dev box for testing.
func onnxRuntimeLibraryName() string {
	switch runtime.GOOS {
	case "windows":
		return "onnxruntime.dll"
	case "darwin":
		return "libonnxruntime.dylib"
	default:
		return "libonnxruntime.so"
	}
}

// executableDir returns the directory containing the running executable.
// The DLL, the model and the settings file all live NEXT TO THE EXE — not in
// the current working directory, which depends on how the app was launched.
func executableDir() (string, error) {
	exe, err := os.Executable()
	if err != nil {
		return "", fmt.Errorf("cannot locate the running executable: %w", err)
	}
	return filepath.Dir(exe), nil
}

// NewDepthEngine loads the ONNX Runtime shared library from dllPath and the
// depth model from modelPath, and prepares an inference session.
//
// Errors are ACTIONABLE (CLAUDE.md §3): if a required file is missing, the
// message tells the user exactly what to download and where to put it, using
// the URLs from models/README.md. app.go stores the error and surfaces it in
// the UI — the app itself keeps running (no panic, no crash).
func NewDepthEngine(modelPath, dllPath string) (*DepthEngine, error) {
	// Check both files up front so the user gets a precise message instead
	// of a cryptic loader error from deep inside ONNX Runtime.
	if _, err := os.Stat(dllPath); err != nil {
		return nil, fmt.Errorf(
			"ONNX Runtime library not found at %q.\n"+
				"Download ONNX Runtime v%s from\n"+
				"%s\n"+
				"and place lib/%s next to the executable (see models/README.md)",
			dllPath, onnxRuntimeVersion, onnxRuntimeDownloadURL(), onnxRuntimeLibraryName())
	}
	if _, err := os.Stat(modelPath); err != nil {
		return nil, fmt.Errorf(
			"depth model not found at %q.\n"+
				"Download it from\n"+
				"https://github.com/fabio-sim/Depth-Anything-ONNX/releases/download/v2.0.0/%s\n"+
				"and save it as models/%s next to the executable (see models/README.md)",
			modelPath, modelFileName, modelFileName)
	}

	// Point the binding at the shared library and initialise the runtime
	// environment. Initialisation is process-global and idempotent-guarded:
	// IsInitialized() avoids a second Init if the engine is ever recreated.
	ort.SetSharedLibraryPath(dllPath)
	if !ort.IsInitialized() {
		if err := ort.InitializeEnvironment(); err != nil {
			// The most common cause is a TOO OLD onnxruntime.dll: the binding
			// requests ORT API version 26, which only ONNX Runtime >= 1.26
			// provides ("Error setting ORT API base" is exactly that case).
			// Spell out the fix so this failure is never cryptic (item 6).
			return nil, fmt.Errorf(
				"failed to initialise ONNX Runtime from %q: %w.\n"+
					"This app requires ONNX Runtime v%s or newer (the Go binding "+
					"requests ORT API version 26; older DLLs fail with "+
					"\"Error setting ORT API base\").\n"+
					"Download v%s from\n%s\n"+
					"and replace the %s next to the executable (see models/README.md)",
				dllPath, err, onnxRuntimeMinVersion, onnxRuntimeVersion,
				onnxRuntimeDownloadURL(), onnxRuntimeLibraryName())
		}
	}
	// Log the version actually loaded — proof at a glance that the DLL next to
	// the exe is the one we expect (item 6: assert/report at startup).
	log.Printf("ONNX Runtime initialised: version %s (pinned %s, minimum %s) from %s",
		ort.GetVersion(), onnxRuntimeVersion, onnxRuntimeMinVersion, dllPath)

	// Read the input/output tensor names from the model itself instead of
	// hard-coding them — different exports of the same model use different
	// names ("image"/"depth", "input"/"output", …).
	inputs, outputs, err := ort.GetInputOutputInfo(modelPath)
	if err != nil {
		return nil, fmt.Errorf("failed to read model metadata from %q: %w", modelPath, err)
	}
	if len(inputs) != 1 || len(outputs) != 1 {
		return nil, fmt.Errorf("unexpected model signature: %d inputs / %d outputs (want 1/1)",
			len(inputs), len(outputs))
	}

	// A "dynamic" session lets us create fresh input/output tensors per Run,
	// which keeps the Infer method self-contained and easy to reason about.
	session, err := ort.NewDynamicAdvancedSession(modelPath,
		[]string{inputs[0].Name}, []string{outputs[0].Name}, nil)
	if err != nil {
		return nil, fmt.Errorf("failed to create inference session: %w", err)
	}

	return &DepthEngine{
		session: session,
		inName:  inputs[0].Name,
		outName: outputs[0].Name,
	}, nil
}

// Close releases the ONNX session. Safe to call on a nil engine.
func (e *DepthEngine) Close() {
	if e == nil || e.session == nil {
		return
	}
	e.session.Destroy()
	e.session = nil
}

// Infer runs depth estimation on the working-copy image and returns the
// per-pixel relative depth map at the image's own size, min-max normalised to
// [0,1] where 1 = closest to the camera. The returned slice is row-major
// (index = y*width + x), matching every other pixel buffer in the pipeline.
func (e *DepthEngine) Infer(img *image.RGBA) ([]float32, int, int, error) {
	if e == nil || e.session == nil {
		return nil, 0, 0, fmt.Errorf("depth engine is not initialised")
	}
	w, h := img.Bounds().Dx(), img.Bounds().Dy()
	if w == 0 || h == 0 {
		return nil, 0, 0, fmt.Errorf("cannot run inference on an empty image")
	}

	// --- Preprocessing (CLAUDE.md §6.2) -----------------------------------
	inputData := preprocessForModel(img)

	inputShape := ort.NewShape(1, 3, modelInputSize, modelInputSize)
	inputTensor, err := ort.NewTensor(inputShape, inputData)
	if err != nil {
		return nil, 0, 0, fmt.Errorf("failed to create input tensor: %w", err)
	}
	defer inputTensor.Destroy()

	// --- Inference --------------------------------------------------------
	// Passing a nil output lets ONNX Runtime allocate the output tensor with
	// whatever shape the model produces (1×518×518 for this export).
	outputs := []ort.Value{nil}
	e.mu.Lock()
	err = e.session.Run([]ort.Value{inputTensor}, outputs)
	e.mu.Unlock()
	if err != nil {
		return nil, 0, 0, fmt.Errorf("depth inference failed: %w", err)
	}
	defer outputs[0].Destroy()

	outTensor, ok := outputs[0].(*ort.Tensor[float32])
	if !ok {
		return nil, 0, 0, fmt.Errorf("model returned an unexpected output type")
	}
	raw := outTensor.GetData()
	// Sanity-check the element count instead of the exact shape: some
	// exports emit 1×518×518, others 1×1×518×518 — same data either way.
	if len(raw) != modelInputSize*modelInputSize {
		return nil, 0, 0, fmt.Errorf("model output has %d values, expected %d",
			len(raw), modelInputSize*modelInputSize)
	}

	// --- Postprocessing (CLAUDE.md §6.3) -----------------------------------
	// The tensor is owned by ONNX Runtime and freed by Destroy above, so copy
	// it before resampling.
	depth518 := make([]float32, len(raw))
	copy(depth518, raw)

	// Bicubic resize of the 518×518 float plane back to the working size,
	// then min-max normalise to [0,1] with the +1e-8 divisor guard.
	depth := resizeFloatPlane(depth518, modelInputSize, modelInputSize, w, h)
	normalizeFloatPlane(depth)
	return depth, w, h, nil
}

// preprocessForModel converts an RGBA image into the flat NCHW float32 tensor
// the model expects: bicubic resize to 518×518, RGB order, divide by 255,
// then ImageNet mean/std normalisation (CLAUDE.md §6.2).
func preprocessForModel(img *image.RGBA) []float32 {
	// Bicubic (CatmullRom) resize to the fixed model input size. This also
	// runs when the image is already 518×518 — Scale is then a plain copy.
	resized := image.NewRGBA(image.Rect(0, 0, modelInputSize, modelInputSize))
	xdraw.CatmullRom.Scale(resized, resized.Bounds(), img, img.Bounds(), xdraw.Src, nil)

	// NCHW layout: all R values first, then all G, then all B. planeSize is
	// the number of pixels per channel plane.
	const planeSize = modelInputSize * modelInputSize
	data := make([]float32, 3*planeSize)
	for y := 0; y < modelInputSize; y++ {
		for x := 0; x < modelInputSize; x++ {
			// Direct Pix access: 4 bytes per pixel (R,G,B,A), row-major.
			off := resized.PixOffset(x, y)
			idx := y*modelInputSize + x
			for c := 0; c < 3; c++ { // c: 0=R, 1=G, 2=B
				v := float32(resized.Pix[off+c]) / 255.0
				data[c*planeSize+idx] = (v - imagenetMean[c]) / imagenetStd[c]
			}
		}
	}
	return data
}

// ---------------------------------------------------------------------------
// Float-plane resampling — x/image/draw only works on images, not on raw
// float planes, so the depth map gets its own small bicubic resampler.
// ---------------------------------------------------------------------------

// catmullRomWeight evaluates the Catmull-Rom cubic kernel at distance t.
// This is the same kernel family x/image/draw's CatmullRom scaler uses, so
// depth resizing matches the quality of the image resizing around it.
func catmullRomWeight(t float64) float64 {
	t = math.Abs(t)
	switch {
	case t < 1:
		return 1.5*t*t*t - 2.5*t*t + 1
	case t < 2:
		return -0.5*t*t*t + 2.5*t*t - 4*t + 2
	default:
		return 0
	}
}

// resizeFloatPlane resamples a row-major float32 plane from (sw×sh) to
// (dw×dh) using separable Catmull-Rom interpolation: first every row is
// resized horizontally, then every column vertically. Separability turns an
// O(16) 2-D kernel into two O(4) 1-D passes.
func resizeFloatPlane(src []float32, sw, sh, dw, dh int) []float32 {
	if sw == dw && sh == dh {
		out := make([]float32, len(src))
		copy(out, src)
		return out
	}

	// Pass 1: horizontal — produce an intermediate plane of size dw×sh.
	tmp := make([]float32, dw*sh)
	resampleAxis(src, tmp, sw, dw, sh, true)
	// Pass 2: vertical — produce the final plane of size dw×dh.
	dst := make([]float32, dw*dh)
	resampleAxis(tmp, dst, sh, dh, dw, false)
	return dst
}

// resampleAxis resizes one axis of a row-major plane with the Catmull-Rom
// kernel. When horizontal is true it maps srcLen→dstLen columns across
// `lines` rows; otherwise srcLen→dstLen rows across `lines` columns.
func resampleAxis(src, dst []float32, srcLen, dstLen, lines int, horizontal bool) {
	// scale maps a destination coordinate back into source space. The ±0.5
	// terms align pixel CENTRES (the standard convention — without it the
	// whole image shifts by half a pixel).
	scale := float64(srcLen) / float64(dstLen)

	for d := 0; d < dstLen; d++ {
		srcPos := (float64(d)+0.5)*scale - 0.5
		base := int(math.Floor(srcPos))
		frac := srcPos - float64(base)

		// The Catmull-Rom kernel spans 4 source samples: base-1 … base+2.
		var weights [4]float64
		var wsum float64
		for i := 0; i < 4; i++ {
			weights[i] = catmullRomWeight(float64(i-1) - frac)
			wsum += weights[i]
		}

		for line := 0; line < lines; line++ {
			var acc float64
			for i := 0; i < 4; i++ {
				// Clamp sample positions to the plane edge ("replicate"
				// border handling) so corners don't darken.
				s := base - 1 + i
				if s < 0 {
					s = 0
				}
				if s >= srcLen {
					s = srcLen - 1
				}
				var v float32
				if horizontal {
					v = src[line*srcLen+s] // walk along a row
				} else {
					v = src[s*lines+line] // walk down a column
				}
				acc += weights[i] * float64(v)
			}
			// Normalise by the weight sum: at the clamped borders the
			// kernel is asymmetric and its raw sum drifts from 1.
			out := float32(acc / wsum)
			if horizontal {
				dst[line*dstLen+d] = out
			} else {
				dst[d*lines+line] = out
			}
		}
	}
}

// normalizeFloatPlane min-max normalises a plane to [0,1] in place, with the
// validated +1e-8 guard on the divisor so a perfectly flat depth map (min ==
// max) yields all zeros instead of dividing by zero (CLAUDE.md §6.3).
func normalizeFloatPlane(p []float32) {
	if len(p) == 0 {
		return
	}
	min, max := p[0], p[0]
	for _, v := range p {
		if v < min {
			min = v
		}
		if v > max {
			max = v
		}
	}
	scale := 1.0 / (float64(max-min) + 1e-8)
	for i, v := range p {
		p[i] = float32(float64(v-min) * scale)
	}
}
