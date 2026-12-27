import { copyFile } from "node:fs/promises";

import { docsKitPlugin } from "@spechtlabs/docs-kit";
import { viteBundler } from "@vuepress/bundler-vite";
import { defineUserConfig } from "vuepress";
import { plumeTheme } from "vuepress-theme-plume";

import { menu } from "./sections";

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

    // The same on every page, because some pages live outside the directory of
    // their section.
    sidebar: { "/": menu },

    markdown: {
      collapse: true,
      mermaid: true,
      image: { figure: true, lazyload: true, size: true },
    },

    watermark: false,
  }),
});
