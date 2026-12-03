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
vi.mock("@/lib/flash", () => ({ setFlash: vi.fn() }))

import { createProject, createService, launchService } from "./actions"

function form(fields: Record<string, string>): FormData {
  const data = new FormData()
  for (const [name, value] of Object.entries(fields)) data.set(name, value)
  return data
}

beforeEach(() => {
  post.mockReset()
  del.mockReset()
})

test("createProject opens the new project", async () => {
  post.mockResolvedValue({ data: { id: 5 }, response: { status: 201 } })
  await expect(createProject({}, form({ name: " shop " }))).rejects.toThrow(
    "redirect:/projects/5",
  )
  expect(post).toHaveBeenCalledWith("/api/projects", { body: { name: "shop" } })
})

test("createService sends the picked repo with its installation", async () => {
  post.mockResolvedValue({
    data: { id: 9, deployment_id: 1 },
    response: { status: 201 },
  })
  await expect(
    createService(
      5,
      {},
      form({
        kind: "repo",
        name: "web",
        repo: "7:acme/shop",
        branch: "main",
        root_dir: "apps/web",
      }),
    ),
  ).rejects.toThrow("redirect:/services/9")
  expect(post).toHaveBeenCalledWith("/api/projects/{id}/services", {
    params: { path: { id: 5 } },
    body: {
      name: "web",
      source: {
        kind: "repo",
        repo: "acme/shop",
        branch: "main",
        root_dir: "apps/web",
        installation_id: 7,
      },
    },
  })
})

test("createService takes a token's repo, which has no installation", async () => {
  post.mockResolvedValue({
    data: { id: 9, deployment_id: 1 },
    response: { status: 201 },
  })
  await expect(
    createService(
      5,
      {},
      form({
        kind: "repo",
        name: "hello",
        repo: "0:acme/hello",
        branch: "main",
      }),
    ),
  ).rejects.toThrow("redirect:/services/9")
  expect(post.mock.calls[0]![1].body.source).toEqual({
    kind: "repo",
    repo: "acme/hello",
    branch: "main",
    root_dir: "",
    installation_id: 0,
  })
})

test("createService says what GitHub said", async () => {
  post.mockResolvedValue({
    error: { error: "GitHub didn't answer." },
    response: { status: 502 },
  })
  const state = await createService(
    5,
    {},
    form({ kind: "image", name: "cache", image: "redis:7" }),
  )
  expect(state).toEqual({
    error: "GitHub didn't answer.",
    values: { kind: "image", name: "cache", image: "redis:7" },
  })
})

test("launchService makes a project named after the service, then the service", async () => {
  post
    .mockResolvedValueOnce({ data: { id: 5 }, response: { status: 201 } })
    .mockResolvedValueOnce({
      data: { id: 9, deployment_id: 1 },
      response: { status: 201 },
    })
  await expect(
    launchService(
      {},
      form({ kind: "image", name: "web", image: "nginx:1.27" }),
    ),
  ).rejects.toThrow("redirect:/services/9")
  expect(post).toHaveBeenNthCalledWith(1, "/api/projects", {
    body: { name: "web" },
  })
  expect(post).toHaveBeenNthCalledWith(2, "/api/projects/{id}/services", {
    params: { path: { id: 5 } },
    body: { name: "web", source: { kind: "image", image: "nginx:1.27" } },
  })
})

test("launchService takes the project back when the service fails", async () => {
  post
    .mockResolvedValueOnce({ data: { id: 5 }, response: { status: 201 } })
    .mockResolvedValueOnce({
      error: { error: "GitHub didn't answer." },
      response: { status: 502 },
    })
  del.mockResolvedValue({ response: { status: 204 } })
  const state = await launchService(
    {},
    form({ kind: "repo", name: "web", repo: "7:acme/shop", branch: "main" }),
  )
  expect(state.error).toBe("GitHub didn't answer.")
  expect(del).toHaveBeenCalledWith("/api/projects/{id}", {
    params: { path: { id: 5 } },
  })
})

test("launchService shows a taken name on the name field", async () => {
  post.mockResolvedValueOnce({
    error: { errors: { name: ["is already taken"] } },
    response: { status: 422 },
  })
  const state = await launchService(
    {},
    form({ kind: "image", name: "web", image: "nginx" }),
  )
  expect(state.errors?.name).toEqual(["is already taken"])
  expect(post).toHaveBeenCalledTimes(1)
})
