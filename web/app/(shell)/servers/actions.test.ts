import { beforeEach, expect, test, vi } from "vitest"

const post = vi.fn()
const put = vi.fn()
vi.mock("@/lib/api/server", () => ({
  api: async () => ({ POST: post, PUT: put }),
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

import { acceptHostKey, setServerRole } from "./actions"

function form(fields: Record<string, string>): FormData {
  const data = new FormData()
  for (const [name, value] of Object.entries(fields)) data.set(name, value)
  return data
}

const answer = (status: number, error?: unknown) => ({
  error,
  response: { status },
})

const atServer = { params: { path: { id: 4 } } }

beforeEach(() => {
  post.mockReset()
  put.mockReset()
  setFlash.mockReset()
})

test("setServerRole sends the build server's SSH settings", async () => {
  put.mockResolvedValue(answer(204))
  await expect(
    setServerRole(
      4,
      {},
      form({
        role: "build",
        ssh_address: " 10.0.0.5 ",
        ssh_user: "",
        ssh_port: "2222",
      }),
    ),
  ).rejects.toThrow("redirect:/servers/4")
  expect(put).toHaveBeenCalledWith("/api/servers/{id}/role", {
    ...atServer,
    body: {
      role: "build",
      ssh_address: "10.0.0.5",
      ssh_user: null,
      ssh_port: 2222,
    },
  })
  expect(setFlash).toHaveBeenCalledWith({ notice: "Role saved." })
})

test("setServerRole sends only the role for node or none", async () => {
  put.mockResolvedValue(answer(204))
  await expect(
    setServerRole(4, {}, form({ role: "", ssh_address: "10.0.0.5" })),
  ).rejects.toThrow("redirect:/servers/4")
  expect(put).toHaveBeenCalledWith("/api/servers/{id}/role", {
    ...atServer,
    body: { role: "" },
  })
})

test("setServerRole hands back the API's field errors", async () => {
  const errors = { role: ["another server already builds: alpha"] }
  put.mockResolvedValue(answer(422, { errors }))
  const values = {
    role: "build",
    ssh_address: "10.0.0.6",
    ssh_user: "root",
    ssh_port: "22",
  }
  expect(await setServerRole(4, {}, form(values))).toEqual({
    errors,
    values,
  })
})

test("setServerRole refuses a port that isn't a number", async () => {
  const values = {
    role: "build",
    ssh_address: "10.0.0.6",
    ssh_user: "root",
    ssh_port: "twenty",
  }
  expect(await setServerRole(4, {}, form(values))).toEqual({
    errors: { ssh_port: ["is not a whole number"] },
    values,
  })
  expect(put).not.toHaveBeenCalled()
})

test("acceptHostKey forgets the pinned key and says so", async () => {
  post.mockResolvedValue(answer(204))
  await expect(acceptHostKey(4)).rejects.toThrow("redirect:/servers/4")
  expect(post).toHaveBeenCalledWith(
    "/api/servers/{id}/host-key/accept",
    atServer,
  )
  expect(setFlash).toHaveBeenCalledWith({
    notice: "The next build pins the server's new host key.",
  })
})
