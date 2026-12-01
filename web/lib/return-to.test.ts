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
  // Dot segments that collapse into a scheme-relative URL.
  ["/..//evil.example", "/"],
  ["/.//evil.example", "/"],
  ["/a/..//evil.example", "/"],
  ["/%2e%2e//evil.example", "/"],
  // Dot segments that stay on the site.
  ["/apps/../servers", "/servers"],
  ["/%2e%2e/apps", "/apps"],
  // Encoded slashes and backslashes stay encoded: a path, not a host.
  ["/%2F", "/%2F"],
  ["/%2F%2Fevil.example", "/%2F%2Fevil.example"],
  ["/%5Cevil.example", "/%5Cevil.example"],
  // Whitespace and control characters, which URL parsing strips.
  ["/\t/evil.example", "/"],
  ["/\n/evil.example", "/"],
  ["/apps\r\n/3", "/"],
  [" /apps", "/"],
  [" //evil.example", "/"],
  // The sign-in page in other spellings.
  ["/session/new?return_to=/apps", "/"],
  ["/session/../session/new", "/"],
  [undefined, "/"],
])("safeReturnTo(%j) is %j", (input, want) =>
  expect(safeReturnTo(input)).toBe(want),
)
