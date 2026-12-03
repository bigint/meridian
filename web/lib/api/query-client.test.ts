import { afterEach, expect, test, vi } from "vitest"
import { ApiError } from "./client"
import { signInAgain, signInPath } from "./query-client"

afterEach(() => {
  vi.unstubAllGlobals()
})

function at(pathname: string, search = "") {
  const assign = vi.fn()
  vi.stubGlobal("window", { location: { pathname, search, assign } })
  return assign
}

test("signInPath comes back to the page", () => {
  expect(signInPath("/apps/3?tab=logs")).toBe(
    "/session/new?return_to=%2Fapps%2F3%3Ftab%3Dlogs",
  )
})

test("signInPath never comes back off the site", () => {
  expect(signInPath("//evil.example")).toBe("/session/new?return_to=%2F")
})

test("signInAgain leaves the sign-in pages alone", () => {
  const assign = at("/session/new", "?return_to=%2F")
  signInAgain(new ApiError(401, { error: "x" }))
  expect(assign).not.toHaveBeenCalled()
})

test("signInAgain ignores anything but a 401", () => {
  const assign = at("/projects/9")
  signInAgain(new ApiError(404, { error: "Not found." }))
  signInAgain(new TypeError("fetch failed"))
  expect(assign).not.toHaveBeenCalled()
})

test("signInAgain sends a 401 to sign in, to come back to the page", () => {
  const assign = at("/apps/3", "?tab=logs")
  signInAgain(new ApiError(401, { error: "x" }))
  expect(assign).toHaveBeenCalledWith(
    "/session/new?return_to=%2Fapps%2F3%3Ftab%3Dlogs",
  )
})
