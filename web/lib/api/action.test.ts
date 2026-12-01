import { expect, test, vi } from "vitest"

// redirect and notFound work by throwing; the stand-ins throw values the
// tests can read.
vi.mock("next/navigation", () => ({
  redirect: (url: string) => {
    throw new Error(`redirect:${url}`)
  },
  notFound: () => {
    throw new Error("notFound")
  },
}))

import { formFailure, tryAgain } from "./action"

const values = { name: "Ada" }

const answer = (status: number, error?: unknown) => ({
  error,
  response: { status },
})

test("formFailure sends a 401 to sign in, to come back to path", () => {
  expect(() => formFailure(answer(401), values, "/projects/3/edit")).toThrow(
    "redirect:/session/new?return_to=%2Fprojects%2F3%2Fedit",
  )
})

test("formFailure never sends a 401 off the site", () => {
  expect(() => formFailure(answer(401), values, "//evil.example")).toThrow(
    "redirect:/session/new?return_to=%2F",
  )
})

test("formFailure calls notFound on a 404", () => {
  expect(() =>
    formFailure(answer(404, { error: "Not found." }), values, "/projects/3"),
  ).toThrow("notFound")
})

test("formFailure hands back a 422's field errors and the values", () => {
  const errors = { name: ["can't be blank"] }
  expect(formFailure(answer(422, { errors }), values, "/settings")).toEqual({
    errors,
    values,
  })
})

test.each([
  ["a 422 with empty errors", answer(422, { errors: {} })],
  ["a 422 with errors that are not an object", answer(422, { errors: "x" })],
  ["a 422 with null errors", answer(422, { errors: null })],
  ["a 422 with no body", answer(422)],
  ["a plain-text 422", answer(422, "Unprocessable")],
  [
    "field errors on a status other than 422",
    answer(400, { errors: { a: ["b"] } }),
  ],
  ["a plain-text 500", answer(500, "boom")],
  ["an unreachable API", null],
])("formFailure says to try again on %s", (_, result) => {
  expect(formFailure(result, values, "/settings")).toEqual({
    error: tryAgain,
    values,
  })
})
