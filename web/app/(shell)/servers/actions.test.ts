import { beforeEach, expect, test, vi } from "vitest"

const post = vi.fn()
const del = vi.fn()
vi.mock("@/lib/api/server", () => ({
  api: async () => ({ POST: post, DELETE: del }),
}))
vi.mock("next/navigation", () => ({
  redirect: (url: string) => {
    throw new Error(`redirect:${url}`)
  },
  notFound: () => {
    throw new Error("notFound")
  },
}))
const setFlash = vi.fn()
vi.mock("@/lib/flash", () => ({
  setFlash: (...args: unknown[]) => setFlash(...args),
}))

import { createJoinLine, removeServer } from "./actions"

function roles(...picked: string[]): FormData {
  const data = new FormData()
  for (const role of picked) data.append("role", role)
  return data
}

beforeEach(() => {
  post.mockReset()
  del.mockReset()
  setFlash.mockReset()
})

test("createJoinLine sends the ticked roles and shows the line once", async () => {
  post.mockResolvedValue({
    data: {
      command: "curl … --token meridian_join_x",
      expires_at: "2026-12-03T11:00:00Z",
    },
    response: { status: 201 },
  })
  expect(await createJoinLine({}, roles("node", "builder"))).toEqual({
    command: "curl … --token meridian_join_x",
    expiresAt: "2026-12-03T11:00:00Z",
  })
  expect(post).toHaveBeenCalledWith("/api/join-tokens", {
    body: { roles: ["node", "builder"] },
  })
})

test("createJoinLine asks for a role before calling the API", async () => {
  expect(await createJoinLine({}, roles())).toEqual({
    errors: { roles: ["pick at least one role"] },
  })
  expect(post).not.toHaveBeenCalled()
})

test("removeServer flashes and goes back to Servers", async () => {
  del.mockResolvedValue({ response: { status: 204 } })
  await expect(removeServer(7)).rejects.toThrow("redirect:/servers")
  expect(del).toHaveBeenCalledWith("/api/servers/{id}", {
    params: { path: { id: 7 } },
  })
  expect(setFlash).toHaveBeenCalledWith({
    notice: "Server removed. Its tokens no longer work.",
  })
})
