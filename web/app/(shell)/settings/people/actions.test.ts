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

import { createInvite, removePerson } from "./actions"

function form(fields: Record<string, string>): FormData {
  const data = new FormData()
  for (const [name, value] of Object.entries(fields)) data.set(name, value)
  return data
}

beforeEach(() => {
  post.mockReset()
  del.mockReset()
  setFlash.mockReset()
})

test("createInvite hands the link back once", async () => {
  post.mockResolvedValue({
    data: { id: 3, url: "https://m.example/invite/abc" },
    response: { status: 201 },
  })
  expect(await createInvite({}, form({ email: "grace@example.com" }))).toEqual({
    url: "https://m.example/invite/abc",
    email: "grace@example.com",
  })
  expect(post).toHaveBeenCalledWith("/api/invites", {
    body: { email: "grace@example.com" },
  })
})

test("createInvite hands back the API's field errors", async () => {
  post.mockResolvedValue({
    error: { errors: { email: ["is already a user"] } },
    response: { status: 422 },
  })
  expect(await createInvite({}, form({ email: "ada@example.com" }))).toEqual({
    errors: { email: ["is already a user"] },
    values: { email: "ada@example.com" },
  })
})

test("removePerson says why it can't remove you", async () => {
  del.mockResolvedValue({
    error: { error: "You can't remove yourself. Ask someone else to." },
    response: { status: 422 },
  })
  await expect(removePerson(1)).rejects.toThrow("redirect:/settings/people")
  expect(setFlash).toHaveBeenCalledWith({
    alert: "You can't remove yourself. Ask someone else to.",
  })
})
