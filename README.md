# Smart Depth-Plane Extractor

A native Windows desktop app that loads a photo, estimates a per-pixel depth
map with a neural network (**Depth Anything V2 Small**, running locally via
ONNX Runtime — no cloud, no Python), slices the image into depth planes
(foreground / middle ground / background / …), lets you tune the slicing and
edge feathering interactively with instant preview, and exports any plane or
combination of planes as a transparent PNG (or a JPG on a background colour) —
including one-click copy to the clipboard for pasting straight into
PowerPoint with transparency. Built with Go and [Wails v2](https://wails.io).

## Why not just use PowerPoint's Remove Background?

PowerPoint's Remove Background gives you **one** binary cut with no depth
awareness: there is no concept of planes, no way to keep "the person AND the
desk but not the wall", and no feather control — edges are hard and often
wrong. This tool understands the scene in 3-D-ish terms: it computes an
actual depth map, splits the photo into **N depth planes** you can toggle
individually, gives you a **live-tunable Photoshop-like feather** for soft,
natural edges, and lets you **export any combination of planes** — nearest
subject only, everything except the background, or any mix in between.

## Features

- **Local neural depth estimation** — Depth Anything V2 Small via ONNX
  Runtime; nothing leaves your machine
- **Load options** — open as-is, downscale to a percentage, or re-encode at
  lower quality before processing
- **Crop** — PowerPoint-style crop rectangle; plane detection re-runs on just
  the zone you care about, and Reset restores the full photo
- **Automatic plane suggestion** — silhouette-score sweep proposes the best
  plane count (2–6); you always have the final word
- **Interactive slicing** — toggle plane chips, invert the selection, watch
  the preview update instantly
- **Refine toolbox** — magic-wand and box include/exclude corrections with
  sensitivity, zone radius and a non-contiguous mode (select all planes +
  wand-exclude the background = one-click logo extraction), 100-step
  undo/redo (Ctrl+Z / Ctrl+Y), mouse-wheel zoom and drag-to-pan
- **Feather control** — Gaussian edge feathering, 0–50 px, live preview
- **Mask cleanup** — morphological open/close with adjustable kernel
- **Transparent PNG export** — native Save-As dialog, output scale 10–100 %,
  alpha preserved
- **JPG export** — flattened on a background colour of your choice, with a
  quality slider
- **Copy to clipboard** — registered "PNG" clipboard format, pastes into
  PowerPoint with transparency intact; respects the output scale and warns
  on oversized payloads
- **Progress bars** — live progress for loading, exporting and copying
- **Settings persistence** — your preferred defaults auto-load at startup

## Screenshots

_Coming soon._

## Download & build

### Recommended: release zip

Grab `smart-depth-plane-extractor-win64.zip` from the
[latest release](../../releases/latest). It contains the exe, the ONNX model
and `onnxruntime.dll` — extract anywhere and run. No installation.

### Build from source

Prerequisites:

- **Go 1.25+**
- **Wails CLI v2** — `go install github.com/wailsapp/wails/v2/cmd/wails@latest`
- **Node.js 20+** (required by the Wails toolchain; the frontend itself has
  zero npm dependencies and no build step)
- **MinGW-w64 gcc** — the ONNX Runtime binding needs CGo; see
  [CLAUDE.md §3](CLAUDE.md) for why this project makes that exception
- The two runtime artefacts (ONNX model + `onnxruntime.dll`) — see
  [models/README.md](models/README.md) for the download URLs

```
wails dev                              # live-reload development window
wails build -platform windows/amd64    # production build → build/bin/
```

## Option reference

| Option | Range / values | Default | Notes |
|---|---|---|---|
| Plane count | Auto, 2–6 | Auto | Auto runs a silhouette-score sweep and suggests the best k |
| Feather | 0–50 px | 4 px | Gaussian σ of the mask blur — the soft-edge control |
| Morphology kernel | 0–21 px | 7 px | Open/close cleanup of speckles and holes |
| Invert selection | on/off | off | Export everything EXCEPT the chosen planes |
| Refine sensitivity | 0–100 | 25 | How far a colour may drift from the wand's seed pixel |
| Refine zone radius | 0–500 px | whole image | Limits the wand's reach around the clicked point |
| Contiguous | on/off | on | Off = the wand matches the colour anywhere in the image |
| Export format | PNG / JPG | PNG | PNG keeps transparency; JPG flattens |
| Output size | 10–100 % | 100 % | Scales export **and** clipboard copies; the lever against huge files |
| JPG quality | 1–100 | 92 | JPEG encoder quality; ignored for PNG |
| JPG background | any colour | white | Only used for JPG export |

## Why is my PNG export bigger than the source JPG?

That is expected, not a bug. JPEG is a **lossy** format that throws away
detail the eye barely notices — a 24 MP photo can squeeze into 9 MB. PNG is
**lossless** (it must be: it is the only common format PowerPoint pastes with
transparency), so the same 24 MP of pixels typically needs 20 MB+ no matter
what created them. There is no "PNG quality" dial that changes this — PNG's
compression level only trades CPU time, not fidelity or much size.

If the file is too big (or pasting a huge copy makes PowerPoint sluggish),
lower **Output size**: 50 % halves each dimension, which is roughly a **4×**
smaller file — and for slides, even 50 % of a 24 MP photo is far more
resolution than a projector will ever show.

## Settings file

The app looks for `smartplanedetection_default.json` **next to the
executable** at startup and silently applies it if present. The **Save
settings** button writes the current UI state to that file, so your preferred
defaults survive restarts. Delete the file to return to factory defaults.

## License

[MIT](LICENSE) — © Oscar Liber.

The Depth Anything V2 Small ONNX model is Apache 2.0 (via
[fabio-sim/Depth-Anything-ONNX](https://github.com/fabio-sim/Depth-Anything-ONNX));
ONNX Runtime is MIT (Microsoft). Neither is committed to this repository —
see [models/README.md](models/README.md).
