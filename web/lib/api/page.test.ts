import { expect, test, vi } from "vitest"

// redirect works by throwing; the stand-in throws a value the tests can read.
vi.mock("next/navigation", () => ({
  redirect: (url: string) => {
    throw new Error(`redirect:${url}`)
  },
  notFound: () => {
    throw new Error("notFound")
  },
}))

import { idParam, pageData } from "./page"

const result = <T>(status: number, data?: T, error?: unknown) => ({
  data,
  error,
  response: new Response(null, { status }),
})

test("pageData returns the data of a success", () => {
  expect(pageData(result(200, { open: true }), "/first_run")).toEqual({
    open: true,
  })
})

test("pageData sends a 401 to sign in, to come back to the page", () => {
  expect(() =>
    pageData(result(401, undefined, { error: "x" }), "/apps/3?tab=logs"),
  ).toThrow("redirect:/session/new?return_to=%2Fapps%2F3%3Ftab%3Dlogs")
})

test("pageData never returns a 401 off the site", () => {
  expect(() => pageData(result(401), "//evil.example")).toThrow(
    "redirect:/session/new?return_to=%2F",
  )
})

test("pageData calls notFound on a 404", () => {
  expect(() =>
    pageData(result(404, undefined, { error: "Not found." }), "/projects/9"),
  ).toThrow("notFound")
})

test("idParam reads an ID of digits", () => {
  expect(idParam("42")).toBe(42)
})

test.each(["abc", "1e3", "-1", "4.2", "", "99999999999999999999"])(
  "idParam calls notFound on %j",
  (raw) => {
    expect(() => idParam(raw)).toThrow("notFound")
  },
)

test.each([
  ["a 500", result(500, undefined, { error: "Something went wrong." })],
  ["a plain-text 502", result(502, undefined, "Bad Gateway")],
  ["a 503", result(503)],
  ["a success with no data", result(200)],
])("pageData throws on %s", (_, failed) => {
  expect(() => pageData(failed, "/first_run")).toThrow(
    /^API call for \/first_run failed: status \d+$/,
  )
})
