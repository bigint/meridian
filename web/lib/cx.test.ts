import { expect, test } from "vitest"
import { cx } from "./cx"

test("cx joins the strings and drops the falsy ones", () => {
  expect(cx("a", false, null, undefined, "", "b")).toBe("a b")
})

test("cx with nothing is empty", () => {
  expect(cx()).toBe("")
})
