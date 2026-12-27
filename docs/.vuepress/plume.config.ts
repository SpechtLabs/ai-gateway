import { defineThemeConfig } from "vuepress-theme-plume";

import { navbar } from "./navigation";

/**
 * @see https://theme-plume.vuejs.press/config/basic/
 */
export default defineThemeConfig({
  logo: "/images/specht.png",

  appearance: true, // Dark mode

  social: [{ icon: "github", link: "https://github.com/SpechtLabs/ai-gateway" }],
  navbarSocialInclude: ["github"],
  aside: true,

  prevPage: true,
  nextPage: true,
  createTime: false,

  footer: {
    message:
      '<a target="_self" href="https://specht-labs.de/impressum/">Impressum</a> - <a target="_self" href="https://specht-labs.de/datenschutz/">Datenschutz</a> - Powered by <a target="_blank" href="https://v2.vuepress.vuejs.org/">VuePress</a>',
    copyright: '<a target="_self" href="https://specht-labs.de/">Specht Labs</a>',
  },

  navbar: [
    { text: "Home", link: "/", icon: "mdi:home" },
    ...navbar,
    {
      text: "Report an issue",
      link: "https://github.com/SpechtLabs/ai-gateway/issues/new/choose",
      icon: "mdi:bug-outline",
    },
  ],
});
