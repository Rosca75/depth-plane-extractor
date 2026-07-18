// export.js — export-to-file (with native Save-As dialog) and copy-to-clipboard.

import {
  apiExportPlanes,
  apiSelectExportPath,
  apiCopyPlanesToClipboard,
  apiOpenOutputFolder,
} from "./api.js";
import { state } from "./state.js";
import { showToast } from "./components.js";
import { previewRequest } from "./preview.js";
import { setBusy } from "./image.js";

/** outputRequest() — OutputRequest (selection + output scale), shared by export and copy. */
function outputRequest() {
  return {
    ...previewRequest(),
    scalePct: state.exportScalePct,
  };
}

/** exportRequest(outputPath) — full ExportRequest for the chosen destination. */
function exportRequest(outputPath) {
  return {
    ...outputRequest(),
    format: state.exportFormat,
    jpgQuality: state.jpgQuality,
    backgroundHex: state.jpgBackgroundHex,
    outputPath,
    // The native Save-As dialog already asked about replacing an existing
    // file, so a path chosen there is an explicit overwrite confirmation (§7.1).
    overwrite: true,
  };
}

/** formatBytes(n) — human-friendly size: 245760 → "240 KB", 23068672 → "22.0 MB". */
function formatBytes(n) {
  if (n < 1024 * 1024) return `${Math.round(n / 1024)} KB`;
  return `${(n / (1024 * 1024)).toFixed(1)} MB`;
}

/**
 * doExport() — ask WHERE to save with the native dialog (item 9), then run
 * the export with a live progress bar (item 4).
 */
async function doExport() {
  const btn = document.getElementById("btn-export");
  btn.disabled = true;
  try {
    // Native Save-As dialog, pre-filled with the derived name ("" = cancelled).
    const path = await apiSelectExportPath(exportRequest(""));
    if (!path) return;

    setBusy(true, "Exporting…");
    const result = await apiExportPlanes(exportRequest(path));
    showToast(
      `Exported ${result.width}×${result.height} (${formatBytes(result.fileSize)})`,
      "success",
      {
        label: "Open folder",
        onClick: () => apiOpenOutputFolder(result.outputPath)
          .catch((err) => showToast(`Could not open folder: ${err}`, "error")),
      },
    );
  } catch (err) {
    showToast(`Export failed: ${String(err?.message ?? err)}`, "error");
  } finally {
    setBusy(false);
    btn.disabled = !state.image;
  }
}

/** doCopy() — transparent PNG at the chosen output scale onto the clipboard. */
async function doCopy() {
  const btn = document.getElementById("btn-copy");
  btn.disabled = true;
  try {
    setBusy(true, "Copying to clipboard…");
    const result = await apiCopyPlanesToClipboard(outputRequest());
    const size = formatBytes(result.pngBytes);
    showToast(
      `Copied ${result.width}×${result.height} (${size}) — paste into PowerPoint with transparency`,
      "success",
    );
    // A huge clipboard payload is what makes Office choke on paste (item 5) —
    // point at the mitigation instead of leaving the user to find out.
    if (result.pngBytes > 15 * 1024 * 1024) {
      showToast(
        `${size} is a lot for the clipboard — lower "Output size" if pasting is slow`,
        "info",
      );
    }
  } catch (err) {
    showToast(`Copy failed: ${String(err?.message ?? err)}`, "error");
  } finally {
    setBusy(false);
    btn.disabled = !state.image;
  }
}

export function initExport() {
  document.getElementById("btn-export").addEventListener("click", doExport);
  document.getElementById("btn-copy").addEventListener("click", doCopy);
}
