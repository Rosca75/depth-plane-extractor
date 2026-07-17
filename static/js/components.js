// components.js — small reusable UI pieces: toasts and confirm dialogs.

/**
 * showToast(message, kind) — transient notification at the bottom of the
 * window. kind: "info" (default), "success", or "error".
 */
/**
 * showToast(message, kind, action) — transient notification. The optional
 * `action` ({ label, onClick }) renders a small button inside the toast,
 * e.g. "Open folder" after an export.
 */
export function showToast(message, kind = "info", action = null) {
  const container = document.getElementById("toast-container");
  const toast = document.createElement("div");
  toast.className = `toast ${kind}`;
  toast.textContent = message;
  if (action) {
    const btn = document.createElement("button");
    btn.className = "toast-action";
    btn.textContent = action.label;
    btn.addEventListener("click", () => {
      action.onClick();
      toast.remove();
    });
    toast.appendChild(btn);
  }
  container.appendChild(toast);
  // Errors linger longer so the user has time to read them; toasts with an
  // action stay longest so the button is actually reachable.
  const ttl = action ? 8000 : kind === "error" ? 6000 : 3000;
  setTimeout(() => toast.remove(), ttl);
}

/**
 * showConfirm(message) — resolves true if the user confirms, false otherwise.
 * Uses the native confirm() for now; a styled in-app dialog can replace it
 * later without changing any caller.
 */
export function showConfirm(message) {
  return Promise.resolve(window.confirm(message));
}
