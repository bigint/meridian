#!/usr/bin/env node
// Writes docs/changelog.mdx from CHANGELOG.md: one Mintlify <Update> per
// release, newest first, so the docs site's Changelog tab says what the file
// says. CHANGELOG.md stays the one place to edit: bin/docs writes the page
// before every preview and check, and git ignores it.
//
//   node script/docs-changelog.mjs    (or bin/docs changelog)
import { readFileSync, writeFileSync } from "node:fs"
import { fileURLToPath } from "node:url"

const root = new URL("..", import.meta.url)
const SOURCE = fileURLToPath(new URL("CHANGELOG.md", root))
const TARGET = fileURLToPath(new URL("docs/changelog.mdx", root))
const REPOSITORY = "https://github.com/bigint/meridian/blob/main/"

// The Markdown docs CHANGELOG.md links to, and where each lives on the site
// now. A section that moved to a page of its own is keyed with its anchor.
// Pages of the Git-driven model, gone from the site, link to GitHub as they
// were.
const PAGES = {
  "docs/agent.md": "/guides/servers",
  "docs/agent.md#traffic": "/guides/traffic",
  "docs/architecture.md": `${REPOSITORY}contributing/architecture.md`,
  "docs/cloudflare-tunnel.md": "https://github.com/bigint/meridian/blob/v0.1.8/docs/guides/cloudflare-tunnel.mdx",
  "docs/guides/move-from-kamal.mdx": "https://github.com/bigint/meridian/blob/72b6358/docs/guides/move-from-kamal.mdx",
  "docs/configuration.md": "/operate/settings",
  "docs/decisions.md": `${REPOSITORY}contributing/decisions.md`,
  "docs/design.md": `${REPOSITORY}contributing/design.md`,
  "docs/install.md": "/install",
  "docs/litestream.md": "/operate/backups",
  "docs/security.md": "/operate/security",
}

const HEADER = `---
title: "Changelog"
description: "What changed in each Meridian release, newest first."
icon: "history"
---

{/* Generated from CHANGELOG.md by script/docs-changelog.mjs. Edit CHANGELOG.md, then run bin/docs changelog. */}

This page is [\`CHANGELOG.md\`](${REPOSITORY}CHANGELOG.md), one entry per release. Upgrade notes sit under **Upgrading** in the release that needs them.
`

const RELEASE = /^(?<label>\S+)(?: \((?<date>[^)]+)\))?$/
const FENCE = /^\s*(```|~~~)/
const CODE_SPAN = /(`+)(?:(?!\1).)+?\1/
const AUTOLINK = /<(https?:\/\/[^>\s]+)>/g
const LINK_TARGET = /\]\(([^)\s]+)\)/g

// CHANGELOG.md's Markdown in, the page's MDX out. Reads and writes nothing.
export function render(markdown) {
  const releases = markdown.split(/^## /m).slice(1)
  if (releases.length === 0) throw new Error("CHANGELOG.md has no ## release headings")
  return HEADER + releases.map(update).join("")
}

function update(release) {
  const newline = release.indexOf("\n")
  const heading = newline < 0 ? release : release.slice(0, newline)
  const rest = newline < 0 ? "" : release.slice(newline + 1)
  const match = RELEASE.exec(heading.trim())
  if (!match) throw new Error(`Unrecognised release heading: ## ${heading}`)
  const { label, date } = match.groups
  const description = label === "Unreleased" ? "Not released yet" : date
  const attributes = [`label="${attribute(label)}"`, description ? `description="${attribute(description)}"` : null]
    .filter(Boolean)
    .join(" ")
  return `\n<Update ${attributes}>\n\n${body(rest).trim()}\n\n</Update>\n`
}

// Subsections become bold lines: every release has its own "Fixed", and
// headings would give the page duplicate anchors. Code blocks pass through.
function body(markdown) {
  let fenced = false
  const lines = markdown.split("\n")
  if (lines.at(-1) === "") lines.pop()
  return lines
    .map((line) => {
      if (FENCE.test(line)) {
        fenced = !fenced
        return line
      }
      if (fenced) return line
      if (line.startsWith("### ")) return `**${text(line.slice(4).trim())}**`
      return text(line)
    })
    .join("\n")
}

// Escapes what MDX would read as JSX or an expression, outside code spans.
function text(line) {
  let out = ""
  let span
  while ((span = CODE_SPAN.exec(line))) {
    out += prose(line.slice(0, span.index)) + span[0]
    line = line.slice(span.index + span[0].length)
  }
  return out + prose(line)
}

function prose(piece) {
  return piece
    .replace(AUTOLINK, (_, url) => `[${url}](${url})`)
    .replace(LINK_TARGET, (_, target) => `](${link(target)})`)
    .replace(/[{}<]/g, (c) => `\\${c}`)
}

function link(target) {
  const hash = target.indexOf("#")
  const path = hash < 0 ? target : target.slice(0, hash)
  const anchor = hash < 0 ? null : target.slice(hash + 1)
  if (path === "" || /^[a-z][a-z0-9+.-]*:/i.test(path)) return target
  if (target in PAGES) return PAGES[target]
  return [PAGES[path] ?? `${REPOSITORY}${path}`, anchor].filter((p) => p !== null).join("#")
}

function attribute(value) {
  return value.replaceAll("&", "&amp;").replaceAll('"', "&quot;")
}

if (process.argv[1] === fileURLToPath(import.meta.url)) {
  writeFileSync(TARGET, render(readFileSync(SOURCE, "utf8")))
  console.log("docs/changelog.mdx")
}
