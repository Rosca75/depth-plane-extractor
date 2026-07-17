// components.js — small reusable UI pieces: toasts and confirm dialogs.

/**
 * showToast(message, kind) — transient notification at the bottom of the
 * window. kind: "info" (default), "success", or "error".
 */
export function showToast(message, kind = "info") {
  const container = document.getElementById("toast-container");
  const toast = document.createElement("div");
  toast.className = `toast ${kind}`;
  toast.textContent = message;
  container.appendChild(toast);
  // Errors linger longer so the user has time to read them.
  setTimeout(() => toast.remove(), kind === "error" ? 6000 : 3000);
}

/**
 * showConfirm(message) — resolves true if the user confirms, false otherwise.
 * Uses the native confirm() for now; a styled in-app dialog can replace it
 * later without changing any caller.
 */
export function showConfirm(message) {
  return Promise.resolve(window.confirm(message));
}
