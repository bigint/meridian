import { afterEach, expect, test, vi } from "vitest"

vi.mock("server-only", () => ({}))
vi.mock("next/headers", () => ({
  headers: async () => new Headers({ cookie: "session_id=abc" }),
  cookies: async () => ({}),
}))

import { api } from "./server"

afterEach(() => {
  vi.unstubAllGlobals()
  vi.unstubAllEnvs()
})

test("the API client never follows a redirect with the token", async () => {
  vi.stubEnv("MERIDIAN_INTERNAL_TOKEN", "test-token")
  const seen: Request[] = []
  vi.stubGlobal("fetch", async (request: Request) => {
    seen.push(request)
    return Response.json({ open: false })
  })

  await (await api()).GET("/api/first_run")

  expect(seen).toHaveLength(1)
  const [request] = seen as [Request]
  expect(request.redirect).toBe("error")
  expect(request.headers.get("X-Meridian-Internal")).toBe("test-token")
  expect(request.headers.get("cookie")).toBe("session_id=abc")
})
