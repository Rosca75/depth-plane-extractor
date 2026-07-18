# CLAUDE.md — Smart Depth-Plane Extractor

> This file is the single source of truth for Claude Code working on this project.
> Read it fully before making any change. Follow every rule without exception.

---

## 1. Project Overview

**Smart Depth-Plane Extractor** is a Go-based native desktop app (Wails v2,
Windows/WebView2) that loads a photograph, estimates a per-pixel depth map with
**Depth Anything V2 Small** (ONNX, run locally via ONNX Runtime — no cloud, no
Python), slices the image into depth planes (foreground / middle ground /
background / …), and exports any plane or combination of planes as a
transparent PNG or a JPG on a solid background — including a one-click **copy
to clipboard** that pastes directly into PowerPoint with transparency.

The pipeline was validated in a Python notebook before this repo existed. The
constants in §6 are the validated ground truth — port them verbatim, never
re-derive them.

**Owner profile:**
- Running on **Windows 11**, Go installed via `winget install GoLang.Go`
- Comfortable with Python, TypeScript/JS, web frontends — **not a Go expert**
- **Go code must be heavily commented** — explain every function and non-obvious block
- Build command: `wails build -platform windows/amd64`
- Dev mode (live reload): `wails dev`
- Prerequisites: Go 1.25+, Wails CLI v2, Node.js 20+ (Wails toolchain),
  WebView2 (pre-installed on Windows 10/11), **MinGW-w64 gcc** (see §3),
  `models/depth_anything_v2_vits.onnx` + `onnxruntime.dll` next to the binary
  (see models/README.md)

---

## 2. Repository Structure

```
smart-depth-plane-extractor/
├── main.go            Wails entry point (wails.Run, //go:embed all:static)
├── app.go             App struct — all public methods bound to the JS frontend
├── types.go           Shared API types + pipeline cache + job state (no logic)
├── depth.go           ONNX session lifecycle, preprocessing, inference, depth cache
├── imageio.go         Image decode, EXIF orientation (hand-rolled APP1 parser), working copy, load options
├── slicer.go          1-D k-means over depth, auto-k via silhouette score
├── mask.go            Plane→mask, morphological open/close, Gaussian feather (box-blur approx for large σ)
├── refine.go          Manual include/exclude toolbox: magic wand, rect, undo/redo op stack
├── export.go          Output-res label/refine upscale, PNG/JPG writers, naming, overwrite guard
├── parallel.go        parallelFor helper — splits pixel loops across CPU cores
├── clipboard_windows.go  Win32 clipboard: registered "PNG" format + CF_DIBV5 fallback, open retry
├── clipboard_other.go    Non-Windows stub (keeps the CI build matrix green)
├── settings.go        smartplanedetection_default.json load/save
├── *_test.go          Unit tests per module
├── wails.json         Wails config (name, author, empty frontend:* fields)
├── go.mod / go.sum
├── build/             appicon.png (1024×1024, Wails picks it up at build time)
├── models/            README.md only — .onnx and .dll are NOT committed
├── .github/workflows/
│   ├── ci.yml         vet + gofmt + build matrix (ubuntu/windows/macos)
│   └── release.yml    tag v* → wails build → zip(exe + dll + model) → release
└── static/            ← active frontend (embedded via //go:embed all:static)
    ├── index.html     3-zone layout: top bar / preview canvas / settings panel + dialogs
    ├── css/           base.css, layout.css, components.css
    └── js/
        ├── app.js         entry point
        ├── state.js       shared state (single source of truth)
        ├── api.js         ALL window.go.main.App.* calls (isolation layer)
        ├── helpers.js     pure utilities (debounce, formatters)
        ├── components.js  showToast(), showConfirm()
        ├── image.js       open/load flow, load-options dialog, busy/progress overlay
        ├── crop.js        PowerPoint-style crop rectangle over the preview
        ├── refine.js      refine tools (wand/box), undo/redo, wheel zoom + pan
        ├── planes.js      plane chips, selection, invert
        ├── settings.js    sliders + settings JSON load/save
        ├── preview.js     debounced preview refresh loop
        └── export.js      Save-As export + clipboard copy
```

---

## 3. Architecture — Wails v2 + ONNX Runtime

### Wails bridge (identical to pptx-compressor)

No HTTP server, no ports, no `fetch()`. `main.go` embeds `static/`; Wails
injects `window.go`; the frontend calls `window.go.main.App.Method(args)`
returning Promises; Go structs serialise via `json:` tags in `types.go`.

### ONNX Runtime — the sanctioned CGo exception

This project **deviates from the pptx-compressor "CGo is forbidden" rule** and
does so deliberately. Neural-network inference requires ONNX Runtime, a C
library. We use `github.com/yalue/onnxruntime_go`, which:

- loads `onnxruntime.dll` **dynamically at runtime** (no link-time dependency,
  works with MinGW on Windows — this is precisely why this library was chosen
  over other bindings),
- still requires CGo to compile its C wrapper, hence **MinGW-w64 gcc** must be
  installed and `CGO_ENABLED=1` set when building.

Rules that follow:
1. `depth.go` is the **only** file allowed to import `onnxruntime_go`.
2. On startup the app looks for `onnxruntime.dll` and
   `models/depth_anything_v2_vits.onnx` **next to the executable**. If either
   is missing, the UI shows a clear, actionable error (with the download URLs
   from models/README.md) — never a panic.
3. If CGo ever becomes untenable, the fallback is the pure-Go binding
   `shota3506/onnxruntime-purego` (unstable as of mid-2026). Isolating all ONNX
   calls in `depth.go` keeps that swap cheap.

### The pipeline cache — the heart of interactivity

Inference costs ~1–2 s; everything downstream costs milliseconds. The user must
be able to drag a slider and see the preview update instantly. Therefore the
pipeline is staged, each stage cached in `types.go`, keyed by the stage above:

| Stage | Cost | Recompute when |
|---|---|---|
| 1. Decode + working-copy downscale (≤ 2048 px longest edge) | ~100 ms | new image loaded |
| 2. Depth inference (518×518 → upscale to working size) | 1–2 s | new image loaded — **never on settings change** |
| 3. K-means slicing → label map | ~50 ms | planeCount changes |
| 4. Mask build: open/close morphology + Gaussian feather | ~30 ms/plane | feather, kernel, or selection changes |
| 5. Preview composite (base64 PNG at preview resolution ≤ 1200 px) | ~30 ms | any of 3–4 |

Never recompute a stage whose inputs did not change. Full-resolution masks are
built **only at export time** (recompute stages 3–5 against the original-size
depth map, upscaled with bicubic interpolation).

### Long-running work

Only stage 2 is slow. It runs in a goroutine with the StartX/GetProgress
polling model from pptx-compressor if it ever exceeds ~2 s; for v1 a simple
await-with-spinner on `LoadImage` is acceptable.

---

## 4. Go Files Reference

### `app.go` — Wails-bound methods

| Method | Signature | Purpose |
|---|---|---|
| `GetAppVersion` | `() string` | Version constant |
| `SelectImageFile` | `() (string, error)` | Native open dialog (jpg/jpeg/png) |
| `LoadImage` | `(req LoadRequest) (ImageInfo, error)` | Stages 1–2 with load options (keep / resize % / recompress) |
| `CropImage` | `(req CropRequest) (ImageInfo, error)` | Crop current image (fractions 0–1), re-run pipeline |
| `ResetCrop` | `() (ImageInfo, error)` | Restore the uncropped master, re-run pipeline |
| `SlicePlanes` | `(req SliceRequest) (SliceResult, error)` | Stage 3 |
| `SuggestPlaneCount` | `() (KSuggestion, error)` | Silhouette sweep k=2..6 |
| `GetPlanePreview` | `(req PreviewRequest) (string, error)` | Stages 4–5, base64 PNG |
| `RefineApply` | `(op RefineRequest) (RefineState, error)` | Wand/rect include/exclude correction |
| `RefineUndo` / `RefineRedo` / `RefineClear` | `() (RefineState, error)` | Refine history (op replay, 100 deep) |
| `SelectExportPath` | `(req ExportRequest) (string, error)` | Native Save-As dialog, "" = cancelled |
| `ExportPlanes` | `(req ExportRequest) (ExportResult, error)` | Output-res export (ScalePct, JpgQuality) |
| `CopyPlanesToClipboard` | `(req OutputRequest) (CopyResult, error)` | Output-res PNG → clipboard, reports size |
| `LoadSettings` / `SaveSettings` | | smartplanedetection_default.json |
| `OpenOutputFolder` | `(path string) error` | Reveal in Explorer |

Long operations (load/export/copy) emit `ProgressEvent` on the Wails event
bus under `"progress"`; the frontend renders a live bar in the busy overlay.

### `types.go` — types, cache, state only. No logic.

---

## 5. Frontend Architecture

Vanilla-JS ES modules, **zero npm dependencies, no build step** (corporate
proxy blocks npm). Same discipline as pptx-compressor:

- **`api.js` is the isolation layer** — no other module touches `window.go`.
- **State lives in `state.js` only.**
- Asset paths have no `/static/` prefix (`fs.Sub` strips it).
- **Debounce every slider** (150 ms) before calling `GetPlanePreview` — the
  user drags continuously; only the settled value hits Go.

### UI layout — 3 zones

```
┌─────────────────────────────────────────────────────────────────┐
│ Top Bar: [Open image…] [path]      [Auto-detect planes] [v0.x]  │
├───────────────────────────────────────────┬─────────────────────┤
│ Preview canvas                             │ Settings panel      │
│ (checkerboard background, selected planes  │ plane count 2–6+Auto│
│  composited live)                          │ plane chips (toggle)│
│                                            │ invert selection    │
│                                            │ feather slider (px) │
│                                            │ morphology kernel   │
│                                            │ export format + bg  │
│                                            │ [Copy] [Export…]    │
│                                            │ [Save settings]     │
└───────────────────────────────────────────┴─────────────────────┘
```

---

## 6. Validated Algorithm Constants — port verbatim, never re-derive

From the approved Python validation notebook:

1. **Model**: `depth_anything_v2_vits.onnx` (fabio-sim/Depth-Anything-ONNX
   v2.0.0). Input `1×3×518×518` float32 NCHW, output `1×518×518` float32
   relative depth. **Higher value = closer to camera.**
2. **Preprocessing**: RGB order, divide by 255, normalise with ImageNet
   constants mean `[0.485, 0.456, 0.406]`, std `[0.229, 0.224, 0.225]`,
   **bicubic** resize to 518×518.
3. **Postprocessing**: bicubic resize back to working size, min-max normalise
   to [0,1] (`+1e-8` guard on the divisor).
4. **Slicing**: 1-D k-means on a **20,000-value random subsample** (seeded,
   reproducible), then assign every pixel to the nearest centroid. Order
   clusters by descending centroid so plane 0 = nearest. Hand-rolled 1-D
   k-means — no ML dependency.
5. **Auto-k**: silhouette score over k ∈ [2,6] on the subsample; present the
   best k as a *suggestion* the user can override. Scores can be nearly flat
   (validated: 0.685 vs 0.698) — the user always has the final word.
6. **Mask cleanup**: morphological open then close, elliptical kernel,
   default 7 px (user-adjustable 0–21).
7. **Feather**: Gaussian blur of the mask, σ = featherPx (default 4,
   range 0–50, the Photoshop-like control — this feature is key).
   *Implementation note:* above kernel radius 16 the exact convolution is
   replaced by the standard 3-pass box-blur approximation (W3C SVG spec /
   Kovesi), keeping cost independent of σ; below that (including the
   validated default σ = 4) the exact Gaussian kernel runs unchanged.
8. **Refinements** (item 3): manual wand/rect corrections form a ±1 layer
   applied after morphology/invert and **before** feathering, upscaled
   nearest-neighbour at export exactly like the label map.

## 7. Domain Rules

1. **Never modify the source image.** Exports are new files
   (`<name>_plane<i>.png` / `<name>_planes.png`) next to the original, never
   overwriting without an explicit overwrite confirmation.
2. **Inference runs exactly once per loaded image.** Any code path that
   re-runs stage 2 on a settings change is a bug.
3. **Preview ≠ export.** Preview works on the ≤ 2048 px working copy; export
   rebuilds masks at original resolution. Feather σ scales proportionally
   (σ_export = σ_preview × originalWidth / workingWidth).
4. **Clipboard copy uses the registered "PNG" clipboard format** (alpha
   preserved — PowerPoint pastes it transparently). CF_DIB alone loses alpha.
   Implement via golang.org/x/sys/windows syscalls; no cgo, no extra deps.
5. **Settings JSON**: on startup, if `smartplanedetection_default.json` exists
   next to the executable, load it silently and apply. "Save settings" writes
   the current UI state to that file. Unknown fields are preserved on rewrite.
6. **EXIF orientation must be honoured** on load (JPEG from phones), else
   depth maps are rotated relative to the display.

## 8. Coding Rules

1. **Read before writing.** Never assume a file's contents.
2. **stdlib-first.** Approved dependencies: Wails v2, `yalue/onnxruntime_go`
   (depth.go only), `golang.org/x/image` (bicubic/CatmullRom resize),
   `golang.org/x/sys` (clipboard syscalls). Anything else needs owner sign-off.
3. **CGo is allowed for onnxruntime_go only** (§3). Everything else stays CGo-free.
4. **No HTTP, no fetch().** All Go ↔ JS via `window.go.main.App.*`.
5. **State in `state.js` only; Wails calls in `api.js` only.**
6. **Comment all Go code.** The owner is not a Go expert.
7. **Test after every change.** `go build ./...`, `go test ./...`, then
   `wails dev` and verify in the native window.
8. **Performance is a feature.** Any settings change must reach the preview in
   < 150 ms after debounce on a 24 MP source. Profile before optimising.
