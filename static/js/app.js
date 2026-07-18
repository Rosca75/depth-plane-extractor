// app.js — entry point. Imports every module and wires up initialisation.
// No other module should attach a DOMContentLoaded listener.

import { apiGetAppVersion } from "./api.js";
import { state } from "./state.js";
import { showToast } from "./components.js";
import { initImage } from "./image.js";
import { initPlanes } from "./planes.js";
import { initSettings } from "./settings.js";
import { initPreview } from "./preview.js";
import { initExport } from "./export.js";
import { initCrop } from "./crop.js";
import { initRefine } from "./refine.js";

async function init() {
  // Prove the Go ↔ JS bridge works: fetch the version from the Go backend
  // and display it in the top bar. If this shows "v0.0.1", the bridge is up.
  try {
    const version = await apiGetAppVersion();
    state.appVersion = version;
    document.getElementById("app-version").textContent = `v${version}`;
  } catch (err) {
    document.getElementById("app-version").textContent = "v?";
    showToast(`Bridge error: ${err}`, "error");
  }

  // Initialise every feature module (all stubs for now — BUILD.md phases).
  initImage();
  initPlanes();
  initSettings();
  initPreview();
  initExport();
  initCrop();
  initRefine();
}

document.addEventListener("DOMContentLoaded", init);
