import { beforeEach, expect, test, vi } from "vitest"

const del = vi.fn()
// Set to make the API unreachable: fetch rejects.
let unreachable = false
vi.mock("@/lib/api/server", () => ({
  api: async () => ({
    DELETE: async () => {
      if (unreachable) throw new Error("fetch failed")
      return { response: new Response(null, { status: 204 }) }
    },
  }),
}))
vi.mock("next/headers", () => ({
  cookies: async () => ({ delete: del }),
}))
vi.mock("next/navigation", () => ({
  redirect: (url: string) => {
    throw new Error(`redirect:${url}`)
  },
}))

import { signOut } from "./actions"

beforeEach(() => {
  del.mockReset()
  unreachable = false
})

test("signOut clears the cookie and goes to the sign-in page", async () => {
  await expect(signOut()).rejects.toThrow("redirect:/session/new")
  expect(del).toHaveBeenCalledWith("session_id")
})

test("signOut does the same when the API is unreachable", async () => {
  unreachable = true
  await expect(signOut()).rejects.toThrow("redirect:/session/new")
  expect(del).toHaveBeenCalledWith("session_id")
})
