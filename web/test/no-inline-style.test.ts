import { readdirSync, readFileSync } from "node:fs"
import { join } from "node:path"
import { expect, test } from "vitest"

const root = join(import.meta.dirname, "..")

// tsxFiles lists every .tsx file under dir, or nothing if dir does not exist.
function tsxFiles(dir: string): string[] {
  let entries
  try {
    entries = readdirSync(dir, { withFileTypes: true, recursive: true })
  } catch {
    return []
  }
  return entries
    .filter((e) => e.isFile() && e.name.endsWith(".tsx"))
    .map((e) => join(e.parentPath, e.name))
}

const files = ["app", "components"].flatMap((d) => tsxFiles(join(root, d)))

test("there are .tsx files to check", () => {
  expect(files.length).toBeGreaterThan(0)
})

// The error pages stand in for Next.js' own, which style themselves inline.
test.each(["app/error.tsx", "app/global-error.tsx", "app/not-found.tsx"])(
  "%s is among them",
  (file) => {
    expect(files).toContain(join(root, file))
  },
)

test.each(files.map((f) => [f.slice(root.length + 1), f]))(
  "%s has no inline style attribute",
  (_, file) => {
    expect(readFileSync(file, "utf8")).not.toMatch(/\bstyle=\{/)
  },
)
