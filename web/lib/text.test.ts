import { expect, test } from "vitest"
import { parameterize, pluralize, toSentence, truncate } from "./text"

test("pluralize", () => {
  expect(pluralize(1, "parse error")).toBe("1 parse error")
  expect(pluralize(2, "parse error")).toBe("2 parse errors")
  expect(pluralize(0, "problem")).toBe("0 problems")
})

test("toSentence", () => {
  expect(toSentence([])).toBe("")
  expect(toSentence(["a"])).toBe("a")
  expect(toSentence(["a", "b"])).toBe("a and b")
  expect(toSentence(["a", "b", "c"])).toBe("a, b, and c")
})

test("truncate cuts to the length, the last three characters being dots", () => {
  const cut = truncate("x".repeat(600), 500)
  expect(cut).toBe("x".repeat(497) + "...")
  expect(cut).toHaveLength(500)
  expect(truncate("short", 500)).toBe("short")
  expect(truncate("x".repeat(500), 500)).toBe("x".repeat(500))
})

test("parameterize", () => {
  expect(parameterize("Parse errors")).toBe("parse-errors")
  expect(parameterize("Configs found")).toBe("configs-found")
  expect(parameterize("  Café & bar!  ")).toBe("cafe-bar")
})
