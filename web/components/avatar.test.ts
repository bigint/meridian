import { expect, test } from "vitest"
import { initials, tone } from "./avatar"

test("initials are the first letters of the first two words", () => {
  expect(initials("Ada Lovelace")).toBe("AL")
  expect(initials("ada byron lovelace")).toBe("AB")
})

test("a single word gives its first two letters", () => {
  expect(initials("ada")).toBe("AD")
})

test("a name with no letters gives a question mark", () => {
  expect(initials("")).toBe("?")
  expect(initials("--")).toBe("?")
})

test("the tone is the same for the same name and one of five", () => {
  expect(tone("Ada")).toBe(tone("Ada"))
  for (const name of ["Ada", "Grace", "Linus", "", "Margaret"]) {
    expect(tone(name)).toBeGreaterThanOrEqual(0)
    expect(tone(name)).toBeLessThan(5)
  }
})
