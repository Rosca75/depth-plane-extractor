// helpers.js — pure utility functions. No state, no DOM, no Wails calls.

/**
 * debounce(fn, waitMs) — returns a wrapper that delays calling `fn` until
 * `waitMs` ms have passed without another call. Used on every slider so only
 * the settled value hits the Go backend (CLAUDE.md §5: 150 ms).
 */
export function debounce(fn, waitMs = 150) {
  let timer = null;
  return (...args) => {
    clearTimeout(timer);
    timer = setTimeout(() => fn(...args), waitMs);
  };
}

/**
 * formatMs(ms) — human-friendly duration: 87 → "87 ms", 1534 → "1.5 s".
 */
export function formatMs(ms) {
  return ms < 1000 ? `${Math.round(ms)} ms` : `${(ms / 1000).toFixed(1)} s`;
}
