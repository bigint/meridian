import { expect, test } from "vitest"
import { safeReturnTo } from "./return-to"

test.each([
  ["/apps/3", "/apps/3"],
  ["/servers?region=sgp", "/servers?region=sgp"],
  ["//evil.example", "/"],
  ["https://evil.example/x", "/"],
  ["/\\evil.example", "/"],
  ["javascript:alert(1)", "/"],
  ["apps", "/"],
  ["", "/"],
  [null, "/"],
  ["/session/new", "/"],
])("safeReturnTo(%j) is %j", (input, want) =>
  expect(safeReturnTo(input)).toBe(want),
)
