import { beforeEach, expect, test, vi } from "vitest"
import { answer, form, problems } from "@/test/api"
import { createProject, createService, launchService } from "./changes"

const api = vi.hoisted(() => ({
  GET: vi.fn(),
  POST: vi.fn(),
  PUT: vi.fn(),
  PATCH: vi.fn(),
  DELETE: vi.fn(),
}))
vi.mock("@/lib/api/client", async (original) => ({
  ...(await original<typeof import("@/lib/api/client")>()),
  api,
}))

beforeEach(() => {
  for (const call of Object.values(api)) call.mockReset()
})

test("createProject makes the project, named without spaces", async () => {
  api.POST.mockResolvedValue(answer(201, { id: 5 }))
  expect(await createProject(form({ name: " shop " }))).toEqual({ id: 5 })
  expect(api.POST).toHaveBeenCalledWith("/api/projects", {
    body: { name: "shop" },
  })
})

test("createService sends the picked repo with its installation", async () => {
  api.POST.mockResolvedValue(answer(201, { id: 9, deployment_id: 1 }))
  expect(
    await createService(
      5,
      form({
        kind: "repo",
        name: "web",
        repo: "7:acme/shop",
        branch: "main",
        root_dir: "apps/web",
      }),
    ),
  ).toEqual({ id: 9, deployment_id: 1 })
  expect(api.POST).toHaveBeenCalledWith("/api/projects/{id}/services", {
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
  api.POST.mockResolvedValue(answer(201, { id: 9, deployment_id: 1 }))
  await createService(
    5,
    form({ kind: "repo", name: "hello", repo: "0:acme/hello", branch: "main" }),
  )
  expect(api.POST.mock.calls[0]![1].body.source).toEqual({
    kind: "repo",
    repo: "acme/hello",
    branch: "main",
    root_dir: "",
    installation_id: 0,
  })
})

test("createService says what GitHub said", async () => {
  api.POST.mockResolvedValue(answer(502, { error: "GitHub didn't answer." }))
  expect(
    await problems(
      createService(
        5,
        form({ kind: "image", name: "cache", image: "redis:7" }),
      ),
    ),
  ).toEqual({ error: "GitHub didn't answer." })
})

test("launchService makes a project named after the service, then the service", async () => {
  api.POST.mockResolvedValueOnce(answer(201, { id: 5 })).mockResolvedValueOnce(
    answer(201, { id: 9, deployment_id: 1 }),
  )
  expect(
    await launchService(
      form({ kind: "image", name: "web", image: "nginx:1.27" }),
    ),
  ).toEqual({ id: 9, deployment_id: 1 })
  expect(api.POST).toHaveBeenNthCalledWith(1, "/api/projects", {
    body: { name: "web" },
  })
  expect(api.POST).toHaveBeenNthCalledWith(2, "/api/projects/{id}/services", {
    params: { path: { id: 5 } },
    body: { name: "web", source: { kind: "image", image: "nginx:1.27" } },
  })
})

test("launchService takes the project back when the service fails", async () => {
  api.POST.mockResolvedValueOnce(answer(201, { id: 5 })).mockResolvedValueOnce(
    answer(502, { error: "GitHub didn't answer." }),
  )
  api.DELETE.mockResolvedValue(answer(204))
  expect(
    await problems(
      launchService(
        form({
          kind: "repo",
          name: "web",
          repo: "7:acme/shop",
          branch: "main",
        }),
      ),
    ),
  ).toEqual({ error: "GitHub didn't answer." })
  expect(api.DELETE).toHaveBeenCalledWith("/api/projects/{id}", {
    params: { path: { id: 5 } },
  })
})

test("launchService shows a taken name on the name field", async () => {
  api.POST.mockResolvedValueOnce(
    answer(422, { errors: { name: ["is already taken"] } }),
  )
  const shown = await problems(
    launchService(form({ kind: "image", name: "web", image: "nginx" })),
  )
  expect(shown.errors?.name).toEqual(["is already taken"])
  expect(api.POST).toHaveBeenCalledTimes(1)
})
