import { expect, test } from "vitest"
import { flashCookie, parseFlash } from "./flash-cookie"

test("the cookie is named flash", () => {
  expect(flashCookie).toBe("flash")
})

test("parseFlash reads a notice and an alert", () => {
  expect(parseFlash('{"id":"a","notice":"Saved."}')).toEqual({
    id: "a",
    notice: "Saved.",
  })
  expect(parseFlash('{"id":"a","alert":"No."}')).toEqual({
    id: "a",
    alert: "No.",
  })
})

test.each([
  ["undefined", undefined],
  ["empty", ""],
  ["not json", "not json"],
  ["an array", "[]"],
  ["no message", '{"id":"a"}'],
  ["no id", '{"notice":"x"}'],
  ["a notice that is no text", '{"id":"a","notice":5}'],
])("parseFlash is null for %s", (_, value) => {
  expect(parseFlash(value)).toBeNull()
})

test("parseFlash keeps nothing but the id and the messages", () => {
  expect(parseFlash('{"id":"a","notice":"x","other":"y"}')).toEqual({
    id: "a",
    notice: "x",
  })
})
