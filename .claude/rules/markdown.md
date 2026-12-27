---
description: "Markdown conventions for repository documentation"
paths:
  - "**/*.md"
---

# Markdown conventions

This repository's Markdown is read in GitHub and published with VuePress
(`docs/`, theme Plume) to the ai-gateway documentation site. Documentation follows
the Diátaxis model: `getting-started` (tutorials), `guides` (how-to),
`reference`, and `understanding` (explanation). A page is one of the four
kinds and never a mix: steps go into a guide, the reasons into
`understanding`, complete lists into `reference`. Design records and the
roadmap live in `project`. Every page is listed by hand in
`docs/.vuepress/navigation.ts`, and the build fails for a page that is not.

## Headings

- Start standalone documents with one H1.
- Use H2 for sections and H3 for subsections. Avoid H4 and never use H5/H6.
- Keep headings stable because renaming one breaks inbound anchor links.
- Do not number headings manually or add a generated table of contents.
- A heading that is a link target has no apostrophe and no leading digit: GitHub and VuePress turn both into different anchors.

## Lists and tables

- Use `-` for bullets and `1.` for ordered lists.
- Indent nested items by two spaces.
- Put a blank line before and after lists.
- Use standard pipe tables and alignment markers. Do not pad cells merely to
  align source columns.

## Code blocks

Always use fenced, language-tagged blocks: `go`, `yaml`, `bash`, `console`,
`json`, `dockerfile`, or `mermaid`. Use `console` when showing both commands
and their output.

## Links and images

- Use relative links between repository Markdown files and keep the `.md`
  extension so links work in GitHub and documentation renderers.
- Use descriptive external-link text, never bare URLs or "click here".
- Include alt text for every image. Prefer Mermaid or SVG for diagrams.
- Do not commit screenshots containing secrets or internal hostnames.

## Prose

- There is no hard line-length cap. Prefer one sentence per line for clean
  semantic diffs.
- Backtick flags, field names, types, commands, and file paths.
- Use direct, task-oriented language without filler or emojis.
- Do not commit `TODO` or `TBD` placeholders to `main`.

Before opening a documentation PR, run `mise run lint:md` and `mise run docs:build`, and verify each
new or changed link.
