import { readdirSync, readFileSync } from "node:fs"
import { join } from "node:path"
import { expect, test } from "vitest"

const root = join(import.meta.dirname, "..")

// filesWith lists every file under dir with the extension, or nothing if dir
// does not exist.
function filesWith(dir: string, ext: string): string[] {
  let entries
  try {
    entries = readdirSync(dir, { withFileTypes: true, recursive: true })
  } catch {
    return []
  }
  return entries
    .filter((e) => e.isFile() && e.name.endsWith(ext))
    .map((e) => join(e.parentPath, e.name))
}

const files = ["app", "components"]
  .flatMap((d) => filesWith(join(root, d), ".tsx"))
  .map((f) => [f.slice(root.length + 1), f] as const)
const cssFiles = filesWith(join(root, "app/styles"), ".css").map(
  (f) => [f.slice(root.length + 1), f] as const,
)

const STRING = /"((?:[^"\\]|\\.)*)"|'((?:[^'\\]|\\.)*)'|`((?:[^`\\]|\\.)*)`/g

// classText returns every string literal and template-literal chunk inside a
// className= attribute or a cx( call.
function classText(source: string): string[] {
  const out: string[] = []
  const starts = /className=|\bcx\(/g
  let m
  while ((m = starts.exec(source))) {
    const from = m.index + m[0].length
    let end = from
    if (m[0] === "cx(" || source[from] === "{") {
      // Scan to the matching close, so literals nested in expressions count.
      let depth = m[0] === "cx(" ? 1 : 0
      for (end = from; end < source.length; end++) {
        const c = source[end]
        if (c === "{" || c === "(") depth++
        if (c === "}" || c === ")") depth--
        if (depth === 0) {
          end++
          break
        }
      }
    } else {
      // className="...": just the literal.
      end =
        from +
        (/^(?:"[^"]*"|'[^']*')/.exec(source.slice(from))?.[0].length ?? 0)
    }
    for (const s of source.slice(from, end).matchAll(STRING))
      out.push(s[1] ?? s[2] ?? s[3] ?? "")
  }
  return out
}

// stringsOf returns every string literal in source, skipping comments. It
// walks the text once, so an apostrophe in a comment cannot pair with a quote
// elsewhere and a // after code on the same line is still a comment.
function stringsOf(source: string): string[] {
  const out: string[] = []
  let i = 0
  while (i < source.length) {
    const c = source[i]
    if (c === "/" && source[i + 1] === "/") {
      while (i < source.length && source[i] !== "\n") i++
    } else if (c === "/" && source[i + 1] === "*") {
      const end = source.indexOf("*/", i + 2)
      i = end < 0 ? source.length : end + 2
    } else if (c === '"' || c === "'" || c === "`") {
      let j = i + 1
      while (j < source.length && source[j] !== c)
        j += source[j] === "\\" ? 2 : 1
      out.push(source.slice(i + 1, j))
      i = j + 1
    } else i++
  }
  return out
}

// uiTokens returns every class name in every string literal of a source file.
// components/ui/ keeps its classes in variant maps (const variants = { … }),
// outside className= and cx(, so the whole file counts.
function uiTokens(source: string): string[] {
  return stringsOf(source)
    .flatMap((t) => t.replace(/\$\{[^}]*\}/g, " ").split(/\s+/))
    .filter(Boolean)
}

// tokens splits class text into class names. A template's ${…} is blanked.
function tokens(source: string): string[] {
  return classText(source)
    .flatMap((t) => t.replace(/\$\{[^}]*\}/g, " ").split(/\s+/))
    .filter(Boolean)
}

// badTokens returns the class tokens in a source file that match re.
function badTokensIn(source: string, re: RegExp): string[] {
  return tokens(source).filter((t) => re.test(t))
}
function badTokens(file: string, re: RegExp): string[] {
  return badTokensIn(readFileSync(file, "utf8"), re)
}

// Only these variants may take brackets: they test an attribute or state, not
// a media query or a selector.
const BRACKETED =
  /(^|:)(?!(?:data|aria|has|not|in|group-data|peer-data|group-aria|peer-aria|group-has|peer-has)-\[[^\]]*\]:)-?[a-z-]*\[|\]!|!$/
const ARBITRARY = /(^|:)\[/
const IMPORTANT = /(^|:)!|!$/
const RAW_PALETTE =
  /(^|:)(bg|text|border|ring|fill|stroke|outline|divide|from|to|via|shadow|accent|caret|decoration)-(slate|gray|zinc|neutral|stone|red|orange|amber|yellow|lime|green|emerald|teal|cyan|sky|blue|indigo|violet|purple|fuchsia|pink|rose)-\d/
const DARK = /(^|:)dark:/

const uiFiles = filesWith(join(root, "components/ui"), ".tsx").map(
  (f) => [f.slice(root.length + 1), f] as const,
)

test("app.css is the only stylesheet the layout imports", () => {
  const imports = readFileSync(join(root, "app/layout.tsx"), "utf8").match(
    /import ".*\.css"/g,
  )
  expect(imports).toEqual(['import "./styles/app.css"'])
})

test("there are .tsx files to check", () => {
  expect(files.length).toBeGreaterThan(0)
})

test("there are ui files to check", () => {
  expect(uiFiles.length).toBeGreaterThan(0)
})

test.each(files)("%s has no bracketed values", (_, f) =>
  expect(badTokens(f, BRACKETED)).toEqual([]),
)
test.each(files)("%s has no arbitrary variants or properties", (_, f) =>
  expect(badTokens(f, ARBITRARY)).toEqual([]),
)
test.each(files)("%s has no important modifier", (_, f) =>
  expect(badTokens(f, IMPORTANT)).toEqual([]),
)
test.each(files)("%s uses no raw palette colour", (_, f) =>
  expect(badTokens(f, RAW_PALETTE)).toEqual([]),
)
test.each(files)("%s has no dark: variant", (_, f) =>
  expect(badTokens(f, DARK)).toEqual([]),
)
const RULES = {
  bracketed: BRACKETED,
  arbitrary: ARBITRARY,
  important: IMPORTANT,
  "raw palette": RAW_PALETTE,
  dark: DARK,
}
test.each(uiFiles)("%s variant maps obey every class rule", (_, f) => {
  const found = uiTokens(readFileSync(f, "utf8"))
  for (const [name, re] of Object.entries(RULES))
    expect(
      found.filter((t) => re.test(t)),
      name,
    ).toEqual([])
})
test("a bad class in a ui variant map fails", () => {
  const src = `const variants = { primary: "bg-zinc-800 p-2", plain: "w-[2px]" } // it's here
// it's a comment
/* and "bg-red-500" in a block */
const more = { a: "[&_svg]:size-4", b: "!p-2" }
const ok = { default: "bg-canvas" }`
  const found = uiTokens(src)
  expect(found.filter((t) => RAW_PALETTE.test(t))).toEqual(["bg-zinc-800"])
  expect(found.filter((t) => BRACKETED.test(t))).toContain("w-[2px]")
  expect(found.filter((t) => RULES.dark.test(t))).toEqual([])
  expect(found.filter((t) => ARBITRARY.test(t))).toEqual(["[&_svg]:size-4"])
  expect(found.filter((t) => IMPORTANT.test(t))).toEqual(["!p-2"])
  expect(found).toContain("bg-canvas")
})

test("app/styles holds only app.css", () => {
  expect(readdirSync(join(root, "app/styles"))).toEqual(["app.css"])
})

test.each(cssFiles)("%s has no px", (_, f) =>
  expect(readFileSync(f, "utf8").replace(/\/\*[\s\S]*?\*\//g, "")).not.toMatch(
    /\d(\.\d+)?px\b/,
  ),
)

// The rules themselves: each catches a known-bad class and spares a good one.
const wrap = (c: string) => `<div className="${c}" />`
test.each([
  ["bracketed values", BRACKETED, "w-[2px]", "data-[state=live]:text-ok"],
  [
    "bracketed variants",
    BRACKETED,
    "max-[600px]:hidden",
    "aria-[current=page]:bg-raised",
  ],
  [
    "bracketed variants",
    BRACKETED,
    "group-[.open]:block",
    "has-[input:checked]:bg-raised",
  ],
  [
    "bracketed variants",
    BRACKETED,
    "min-[40rem]:flex",
    "group-data-[collapsed]:hidden",
  ],
  ["variable references", BRACKETED, "w-[2px]", "w-(--share)"],
  ["arbitrary variants", ARBITRARY, "[&_svg]:size-4", "sm:size-4"],
  ["arbitrary variants", ARBITRARY, "sm:[&_svg]:size-4", "sm:size-4"],
  ["arbitrary properties", ARBITRARY, "[--x:1]", "w-(--share)"],
  ["important", IMPORTANT, "!p-2", "p-2"],
  ["important", IMPORTANT, "p-2!", "p-2"],
  ["raw palette", RAW_PALETTE, "bg-zinc-800", "bg-canvas"],
  ["raw palette", RAW_PALETTE, "hover:bg-zinc-800", "hover:bg-raised"],
  ["dark variants", DARK, "dark:bg-canvas", "bg-canvas"],
])("the %s rule tells bad from good", (_, re, bad, good) => {
  expect(badTokensIn(wrap(bad), re)).toEqual([bad])
  expect(badTokensIn(wrap(good), re)).toEqual([])
  expect(badTokensIn(`cx("a", \`${bad} \${x}\`)`, re)).toEqual([bad])
})

// Tailwind's flex-col only sets the direction: without flex or inline-flex the
// element is a block and its gap does nothing. (The old .flex-col implied
// display:flex.) A string with flex-col must also say flex.
const FLEX_COL = /(^|:)flex-col$/
const FLEX = /(^|:)(flex|inline-flex)$/
function flexColAlone(source: string): string[] {
  return classText(source).filter((text) => {
    const names = text.replace(/\$\{[^}]*\}/g, " ").split(/\s+/)
    return (
      names.some((t) => FLEX_COL.test(t)) && !names.some((t) => FLEX.test(t))
    )
  })
}
test.each(files)("%s has no flex-col without flex", (_, f) =>
  expect(flexColAlone(readFileSync(f, "utf8"))).toEqual([]),
)
test("the flex-col rule catches a bare flex-col and spares a flex one", () => {
  expect(flexColAlone('<ul className="flex-col gap-2" />')).toEqual([
    "flex-col gap-2",
  ])
  expect(flexColAlone('<ul className="flex flex-col gap-2" />')).toEqual([])
  expect(flexColAlone('cx("lg:flex-col", "inline-flex")')).toEqual([
    "lg:flex-col",
  ])
})

// Prettier's Tailwind plugin once trimmed the space out of
// `a${x ? " b" : ""}`, gluing two names into one. A literal inside ${…} must
// keep a leading space, or be empty.
test.each(files)("%s glues no class names in a template", (_, f) =>
  expect(
    [
      ...readFileSync(f, "utf8").matchAll(
        /className=\{`[^`]*\$\{[^}]*\?\s*"([^"]+)"/g,
      ),
    ]
      .map((m) => m[1] ?? "")
      .filter((t) => !/^\s/.test(t) && !t.includes("${")),
  ).toEqual([]),
)
test("the glue rule would have caught the trimmed class", () => {
  const bad = 'className={`step${done ? "step--done" : ""}`}'
  expect(/className=\{`[^`]*\$\{[^}]*\?\s*"([^"]+)"/.exec(bad)?.[1]).toBe(
    "step--done",
  )
})
