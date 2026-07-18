# models/ — runtime artefacts (not committed)

The app expects **two files next to the executable** that are deliberately
**not committed to git** (they are large binaries; `.gitignore` excludes
`models/*.onnx` and `onnxruntime*.dll`):

| File | What it is | Where it lives |
|---|---|---|
| `models/depth_anything_v2_vits.onnx` | Depth Anything V2 Small, ONNX export (~95 MB, Apache 2.0) | `models/` subfolder next to the exe |
| `onnxruntime.dll` | ONNX Runtime **v1.27.1** (Microsoft, MIT) — loaded dynamically at runtime | same folder as the exe |

If either file is missing at startup, the UI shows an actionable error with
these download instructions — the app never panics.

## Release users

Nothing to do: the release zip (`smart-depth-plane-extractor-win64.zip`)
already ships both files in the right places. Extract and run.

## Developers

Download both files manually once:

1. **Model** — from the fabio-sim/Depth-Anything-ONNX release v2.0.0:

   https://github.com/fabio-sim/Depth-Anything-ONNX/releases/download/v2.0.0/depth_anything_v2_vits.onnx

   Save it as `models/depth_anything_v2_vits.onnx` in this repository.

2. **ONNX Runtime v1.27.1** (the version is pinned — keep in sync with the
   `ONNXRUNTIME_VERSION` env var in `.github/workflows/release.yml` and the
   `onnxRuntimeVersion` constant in `depth.go`):

   https://github.com/microsoft/onnxruntime/releases/download/v1.27.1/onnxruntime-win-x64-1.27.1.zip

   Extract `lib/onnxruntime.dll` from that zip into the repository root
   (next to where the exe is built / run from).

   > **Why ≥ 1.26 is required:** the `yalue/onnxruntime_go` v1.31.0 binding is
   > compiled against ORT API version 26. An older DLL (e.g. 1.20.x) makes the
   > app fail at startup with `Error setting ORT API base: 2`. The app logs the
   > loaded runtime version at startup and explains this in its error message.

For `wails dev`, the app resolves both paths relative to the running
executable, so keep the repo-root layout above.
