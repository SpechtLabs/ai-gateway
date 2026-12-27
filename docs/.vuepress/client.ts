import { defineClientConfig } from "vuepress/client";

// The key under which the tab remembers when it last reloaded for new files.
const reloaded = "aigw-docs-reloaded";

// A second reload this soon after the first would be a loop.
const pause = 60_000;

// The shared components (Terminal, AsciinemaCast, VPReleases, VPContributors,
// VPListCompare and the rest) come from @spechtlabs/docs-kit, which registers
// them itself (see config.ts).
export default defineClientConfig({
  enhance() {
    if (typeof window === "undefined") {
      return;
    }

    // A deployment replaces every script of the site, under new names. A
    // tab that was open before then asks for scripts that are gone, and the
    // menu, the icons and the next page stay empty. Loading the page again
    // gets the current ones. If a script is still missing right after
    // that, loading again would not help, so the tab waits a minute.
    window.addEventListener("vite:preloadError", (event) => {
      if (Date.now() - Number(window.sessionStorage.getItem(reloaded) ?? 0) < pause) {
        return;
      }

      event.preventDefault();
      window.sessionStorage.setItem(reloaded, String(Date.now()));
      window.location.reload();
    });
  },
});
