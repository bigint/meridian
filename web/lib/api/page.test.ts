import { expect, test, vi } from "vitest"

// notFound works by throwing; the stand-in throws a value the tests can read.
vi.mock("next/navigation", () => ({
  notFound: () => {
    throw new Error("notFound")
  },
  useParams: () => ({}),
}))

import { idParam } from "./page"

test("idParam reads an ID of digits", () => {
  expect(idParam("42")).toBe(42)
})

test.each(["abc", "1e3", "-1", "4.2", "", "99999999999999999999"])(
  "idParam calls notFound on %j",
  (raw) => {
    expect(() => idParam(raw)).toThrow("notFound")
  },
)
