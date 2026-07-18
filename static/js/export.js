// export.js — export-to-file and copy-to-clipboard actions.

import {
  apiExportPlanes,
  apiCopyPlanesToClipboard,
  apiOpenOutputFolder,
} from "./api.js";
import { state } from "./state.js";
import { showToast, showConfirm } from "./components.js";
import { previewRequest } from "./preview.js";

/** exportRequest(overwrite) — ExportRequest built from the current state. */
function exportRequest(overwrite) {
  return {
    ...previewRequest(),
    format: state.exportFormat,
    backgroundHex: state.jpgBackgroundHex,
    outputPath: "", // "" = backend derives <name>_plane<i>.<ext> next to the source
    overwrite,
  };
}

/**
 * doExport(overwrite) — run the export; on an "already exists" refusal ask
 * the user and retry once with the overwrite flag (never silently — §7.1).
 */
async function doExport(overwrite = false) {
  const btn = document.getElementById("btn-export");
  btn.disabled = true;
  try {
    const result = await apiExportPlanes(exportRequest(overwrite));
    const kb = Math.round(result.fileSize / 1024);
    showToast(`Exported ${result.width}×${result.height} (${kb} KB)`, "success", {
      label: "Open folder",
      onClick: () => apiOpenOutputFolder(result.outputPath)
        .catch((err) => showToast(`Could not open folder: ${err}`, "error")),
    });
  } catch (err) {
    const msg = String(err?.message ?? err);
    if (!overwrite && msg.includes("already exists")) {
      const ok = await showConfirm(`${msg}\n\nOverwrite it?`);
      if (ok) return doExport(true);
    } else {
      showToast(`Export failed: ${msg}`, "error");
    }
  } finally {
    btn.disabled = !state.image;
  }
}

/** doCopy() — full-resolution transparent PNG onto the Windows clipboard. */
async function doCopy() {
  const btn = document.getElementById("btn-copy");
  btn.disabled = true;
  try {
    await apiCopyPlanesToClipboard(previewRequest());
    showToast("Copied — paste into PowerPoint with transparency", "success");
  } catch (err) {
    showToast(`Copy failed: ${err}`, "error");
  } finally {
    btn.disabled = !state.image;
  }
}

export function initExport() {
  document.getElementById("btn-export").addEventListener("click", () => doExport(false));
  document.getElementById("btn-copy").addEventListener("click", doCopy);
}
