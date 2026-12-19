export const themes = ["system", "light", "dark"] as const;
export type Theme = (typeof themes)[number];

const key = "aigw-theme";
const dark = "(prefers-color-scheme: dark)";

/** Runs before the first paint, so that the page doesn't flash in the wrong theme. */
export const themeScript = `try{const t=localStorage.getItem("${key}"),d=document.documentElement.dataset;d.theme=t==="light"||t==="dark"?t:matchMedia("${dark}").matches?"dark":"light";if(t==="light"||t==="dark")d.themeChoice=t}catch{}`;

export function currentTheme(): Theme {
  const chosen = document.documentElement.dataset.themeChoice;
  return chosen === "light" || chosen === "dark" ? chosen : "system";
}

export function applyTheme(theme: Theme): void {
  const data = document.documentElement.dataset;
  if (theme === "system") {
    delete data.themeChoice;
    data.theme = window.matchMedia(dark).matches ? "dark" : "light";
  } else {
    data.themeChoice = theme;
    data.theme = theme;
  }
  try {
    if (theme === "system") localStorage.removeItem(key);
    else localStorage.setItem(key, theme);
  } catch {
    // Without storage the choice lasts until the page is reloaded.
  }
}
