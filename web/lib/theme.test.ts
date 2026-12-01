import { expect, test } from "vitest"
import { themeFrom } from "./theme"

test("only light and dark are themes", () => {
  expect(themeFrom("light")).toBe("light")
  expect(themeFrom("dark")).toBe("dark")
  expect(themeFrom("system")).toBeNull()
  expect(themeFrom("<script>")).toBeNull()
  expect(themeFrom(undefined)).toBeNull()
})
