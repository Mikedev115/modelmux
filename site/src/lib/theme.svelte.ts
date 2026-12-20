export type Theme = "light" | "dark";

// Same key as the hub web UI and the inline script in app.html, so the choice
// carries across pages and never flashes the wrong palette on load.
const THEME_STORE = "modelmux.theme";

// Dark is the default; app.html's inline script sets html[data-theme] before
// first paint and syncTheme() reads it back once the page is in the browser.
export const themeState = $state<{ mode: Theme }>({ mode: "dark" });

export function readTheme(): Theme {
  if (typeof document === "undefined") return "dark";
  return document.documentElement.dataset.theme === "light" ? "light" : "dark";
}

export function syncTheme(): void {
  themeState.mode = readTheme();
}

export function setTheme(mode: Theme): void {
  themeState.mode = mode;
  if (typeof document === "undefined") return;
  document.documentElement.dataset.theme = mode;
  try {
    localStorage.setItem(THEME_STORE, mode);
  } catch {
    // Private modes can refuse storage; the choice still holds for this page.
  }
}

export function toggleTheme(): void {
  setTheme(themeState.mode === "dark" ? "light" : "dark");
}
