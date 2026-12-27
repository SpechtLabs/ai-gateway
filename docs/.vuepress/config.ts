import { copyFile } from "node:fs/promises";
import { join } from "node:path";

import { docsKitPlugin } from "@spechtlabs/docs-kit";
import { viteBundler } from "@vuepress/bundler-vite";
import { defineUserConfig } from "vuepress";
import { plumeTheme } from "vuepress-theme-plume";

import { missing, sidebar } from "./navigation";
import sigilGrammar from "./sigil.tmLanguage.json" with { type: "json" };

// A page that is in no group of the navigation can't be found, and an entry
// without a page leads nowhere. Both stop the build.
const unlisted = missing(join(import.meta.dirname, ".."));
if (unlisted.length > 0) {
  throw new Error(`The navigation in docs/.vuepress/navigation.ts and the pages differ:\n${unlisted.join("\n")}`);
}

const description =
  "One endpoint for many AI providers, with company sign-in, budgets, and rules about which provider may see which data.";

export default defineUserConfig({
  base: "/",
  lang: "en-US",
  title: "ai-gateway",
  description,

  head: [["link", { rel: "icon", type: "image/png", href: "/images/specht.png" }]],

  // The theme and two plugins each install a copy of vue-router. Bundled
  // apart, the copies don't find each other's router and no page renders.
  bundler: viteBundler({ viteOptions: { resolve: { dedupe: ["vue", "vue-router"] } } }),
  shouldPrefetch: false,

  pagePatterns: ["**/*.md", "!.vuepress", "!node_modules"],

  plugins: [
    // The shared SpechtLabs components and the `::: terminal` container.
    // The road map is a file in the format of roadmap.sierrasoftworks.com.
    docsKitPlugin({
      // The releases the download buttons offer, read when the site is built.
      github: { repos: ["SpechtLabs/ai-gateway"] },
      roadmaps: { roadmap: "roadmap.yml" },
    }),
  ],

  // The design decisions link to this file, which is not a page.
  async onGenerated(app) {
    await copyFile(app.dir.source("config.example.yaml"), app.dir.dest("config.example.yaml"));
    // The API explorer reads the OpenAPI document the gateway is built from.
    await copyFile(app.dir.source("../api/schema/openapi.yaml"), app.dir.dest("openapi.yaml"));
  },

  theme: plumeTheme({
    // Where the site is served. The sitemap and the canonical links use it.
    hostname: "https://aigw.specht-labs.de",

    docsRepo: "https://github.com/SpechtLabs/ai-gateway",
    docsDir: "docs",
    docsBranch: "main",

    editLink: true,
    lastUpdated: false,
    contributors: false,

    cache: "filesystem",

    // The pages carry their own title and keep their file path as URL. Left
    // on, the theme rewrites every Markdown file at build time and gives it
    // a random permalink, which would change every URL of the site.
    autoFrontmatter: false,
    search: { provider: "local" },

    // Each section has its own sidebar, so a reader sees the pages of the
    // kind they are reading and nothing else.
    sidebar,

    // Sigil has no grammar in Shiki, so the ```sigil blocks use the one the
    // Sigil editor extension ships. A test keeps the copy equal to the
    // grammar of the Sigil version in go.mod.
    codeHighlighter: {
      langs: [sigilGrammar as any],
    },

    markdown: {
      collapse: true,
      mermaid: true,
      image: { figure: true, lazyload: true, size: true },
    },

    watermark: false,
  }),
});
