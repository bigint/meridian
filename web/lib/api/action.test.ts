import { expect, test } from "vitest"
import { Invalid, problemsOf, tryAgain } from "./action"
import { ApiError } from "./client"

test("problemsOf hands back a 422's field errors", () => {
  const errors = { name: ["can't be blank"] }
  expect(problemsOf(new ApiError(422, { errors }))).toEqual({ errors })
})

test("problemsOf hands back the fields the browser refused", () => {
  const errors = { latitude: ["is not a number"] }
  expect(problemsOf(new Invalid(errors))).toEqual({ errors })
})

test("problemsOf says what the API said", () => {
  expect(
    problemsOf(new ApiError(409, { error: "There are no changes to deploy." })),
  ).toEqual({ error: "There are no changes to deploy." })
})

test("problemsOf is nothing when nothing failed", () => {
  expect(problemsOf(null)).toEqual({})
})

test.each([
  ["a 422 with empty errors", new ApiError(422, { errors: {} })],
  [
    "a 422 with errors that are not an object",
    new ApiError(422, { errors: "x" }),
  ],
  ["a 422 with null errors", new ApiError(422, { errors: null })],
  ["a 422 with no body", new ApiError(422, undefined)],
  ["a plain-text 422", new ApiError(422, "Unprocessable")],
  [
    "field errors on a status other than 422",
    new ApiError(400, { errors: { a: ["b"] } }),
  ],
  ["a plain-text 500", new ApiError(500, "boom")],
  ["an unreachable API", new TypeError("fetch failed")],
])("problemsOf says to try again on %s", (_, error) => {
  expect(problemsOf(error)).toEqual({ error: tryAgain })
})
