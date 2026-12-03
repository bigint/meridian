import { expect, test } from "vitest"
import { contentSecurityPolicy } from "./csp"

test("production policy has no unsafe sources", () => {
  const csp = contentSecurityPolicy("abc123", false)
  expect(csp).toContain("script-src 'self' 'nonce-abc123' 'strict-dynamic'")
  expect(csp).toContain("style-src 'self'")
  expect(csp).toContain("frame-ancestors 'none'")
  expect(csp).toContain("form-action 'self' https://github.com")
  expect(csp).not.toContain("unsafe")
})
