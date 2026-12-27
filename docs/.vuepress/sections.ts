import { existsSync, readdirSync, readFileSync } from "node:fs";
import { join } from "node:path";

// The site follows Diátaxis: one directory per kind of page. The sidebar and
// the menu come from the files, so a new page appears without a change here. A
// page needs a `title` in its front matter, and can set `order` (low comes
// first) and `icon`.

const docs = join(import.meta.dirname, "..");

interface Page {
  text: string;
  link: string;
  icon: string;
  order: number;
}

interface Section {
  text: string;
  icon: string;
  directory: string;
  // Pages that belong here but live elsewhere, because other files link to
  // them.
  extra?: Page[];
}

const sections: Section[] = [
  { text: "Getting started", icon: "mdi:rocket-launch", directory: "getting-started" },
  {
    text: "Guides",
    icon: "mdi:compass",
    directory: "guides",
    extra: [{ text: "The local stack", link: "/local-development.html", icon: "mdi:laptop", order: 0 }],
  },
  { text: "Reference", icon: "mdi:book", directory: "reference" },
  {
    text: "Understanding",
    icon: "mdi:lightbulb",
    directory: "understanding",
    extra: [
      { text: "Design decisions", link: "/plan.html", icon: "mdi:drawing", order: 100 },
      { text: "Design of the MCP gateway", link: "/mcp-plan.html", icon: "mdi:connection", order: 101 },
      { text: "Design of pipelines", link: "/pipelines-plan.html", icon: "mdi:pipe", order: 103 },
      { text: "Roadmap", link: "/roadmap.html", icon: "mdi:map", order: 102 },
    ],
  },
];

function pagesOf(section: Section): Page[] {
  const directory = join(docs, section.directory);
  const files = existsSync(directory) ? readdirSync(directory).filter((file) => file.endsWith(".md")) : [];

  const pages = files.map((file): Page => {
    const source = readFileSync(join(directory, file), "utf8");
    const header = /^---\n([\s\S]*?)\n---/.exec(source)?.[1] ?? "";
    const field = (name: string) => new RegExp(`^${name}:\\s*"?(.*?)"?\\s*$`, "m").exec(header)?.[1];
    const title = field("title");

    if (!title) {
      throw new Error(`docs/${section.directory}/${file} has no title in its front matter`);
    }

    const name = file === "README.md" ? "" : file.replace(/\.md$/, ".html");

    return {
      text: title,
      link: `/${section.directory}/${name}`,
      icon: field("icon") ?? "mdi:file-document-outline",
      order: Number(field("order") ?? 50),
    };
  });

  return [...pages, ...(section.extra ?? [])].sort((a, b) => a.order - b.order || a.text.localeCompare(b.text));
}

// Sections without pages are left out.
export const menu = sections
  .map((section) => ({
    text: section.text,
    icon: section.icon,
    items: pagesOf(section).map(({ text, link, icon }) => ({ text, link, icon })),
  }))
  .filter((section) => section.items.length > 0);
