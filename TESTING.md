# TESTING

## Automated tests

`go test ./...` — unit tests per module (preprocessing, resampler, k-means,
silhouette, morphology, feather, naming, overwrite guard, settings
round-trip). True ONNX inference runs only when `models/depth_anything_v2_vits.onnx`
and the ONNX Runtime library are present next to the repo (see
models/README.md); CI skips it automatically.

## Manual test matrix (BUILD.md Phase 6.2)

Run on a real Windows 11 machine with the model + DLL in place. Record the
result (✅/❌ + notes + date) in the Result column.

### Image pipeline

| # | Case | Expectation | Result |
|---|---|---|---|
| 1 | Portrait with bokeh | Clean 2-plane cut (subject vs blur) | _pending_ |
| 2 | Deep street scene | 4–5 sensible planes | _pending_ |
| 3 | Macro shot | Sensible near/far split | _pending_ |
| 4 | Backlit / low-contrast scene | No crash; planes may be flat — auto-k scores shown | _pending_ |
| 5 | 24 MP Pentax JPG | Load < 4 s; slider-to-preview < 150 ms | _pending_ |
| 6 | PNG with existing alpha | Loads; existing alpha ignored in depth, preserved in source | _pending_ |
| 7 | Phone JPEG with EXIF orientation 6 | Displays upright; depth map matches display | _pending_ |
| 8 | Missing onnxruntime.dll | Actionable error with download URL in preview zone; no crash | _pending_ |
| 9 | Missing model file | Same as above, model URL | _pending_ |
| 10 | Corrupt image file | Clean error toast; app stays usable | _pending_ |

### Clipboard (PNG format + CF_DIBV5 fallback)

| # | Paste target | Expectation | Result |
|---|---|---|---|
| 11 | PowerPoint | Pastes WITH transparency | _pending_ |
| 12 | Word | Pastes (transparency if PNG format honoured) | _pending_ |
| 13 | Paint | Pastes pixels via DIBV5 fallback | _pending_ |

### Settings

| # | Case | Expectation | Result |
|---|---|---|---|
| 14 | Save settings, quit, relaunch | Saved values applied before first render | _pending_ |
| 15 | Corrupt smartplanedetection_default.json | Warning in log, defaults used, no crash | _pending_ |

### Performance validation (BUILD.md Phase 6.3)

Profile stage timings on the 24 MP source (the preview logs
`preview: mask X ms, composite+encode Y ms` per refresh, and the UI shows
"preview N ms"). If the feather slider misses the 150 ms budget at large σ,
optimise the separable Gaussian (downscale-blur-upscale for σ > 12) — only
after measuring.

| Stage | Budget | Measured |
|---|---|---|
| Load + inference (24 MP) | < 4 s | _pending_ |
| Slider change → preview | < 150 ms after debounce | _pending_ |
