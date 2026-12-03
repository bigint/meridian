import { beforeEach, expect, test, vi } from "vitest"

const get = vi.fn()
const patch = vi.fn()
const post = vi.fn()
const put = vi.fn()
const del = vi.fn()
vi.mock("@/lib/api/server", () => ({
  api: async () => ({
    GET: get,
    PATCH: patch,
    POST: post,
    PUT: put,
    DELETE: del,
  }),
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

import { applyChanges, rollback, saveDraft, saveVariables } from "./actions"

function form(fields: Record<string, string | string[]>): FormData {
  const data = new FormData()
  for (const [name, value] of Object.entries(fields)) {
    for (const v of Array.isArray(value) ? value : [value]) data.append(name, v)
  }
  return data
}

const settings = {
  source: {
    kind: "repo" as const,
    repo: "acme/shop",
    branch: "main",
    installation_id: 7,
  },
  build_command: "make",
  port: 8080,
  health_path: "/up",
  restart: { policy: "on-failure" as const, max_retries: 10 },
  auto_deploy: true,
}

function service(draft: unknown = null) {
  return {
    data: { id: 4, settings, draft },
    response: { status: 200 },
  }
}

beforeEach(() => {
  for (const mock of [get, patch, post, put, del, setFlash]) mock.mockReset()
})

test("saveDraft sends only the edited settings, over the settings", async () => {
  get.mockResolvedValue(service())
  patch.mockResolvedValue({ response: { status: 204 } })
  await expect(
    saveDraft(
      4,
      {},
      form({
        section: "deploy",
        health_path: "/health",
        restart_policy: "always",
        max_retries: "0",
      }),
    ),
  ).rejects.toThrow("redirect:/services/4?tab=settings")
  expect(get).toHaveBeenCalledWith("/api/services/{id}", {
    params: { path: { id: 4 } },
  })
  expect(patch).toHaveBeenCalledWith("/api/services/{id}/draft", {
    params: { path: { id: 4 } },
    body: {
      settings: {
        ...settings,
        health_path: "/health",
        restart: { policy: "always", max_retries: 0 },
      },
    },
  })
})

test("saveDraft keeps what the draft already stages", async () => {
  get.mockResolvedValue(service({ ...settings, port: 3000 }))
  patch.mockResolvedValue({ response: { status: 204 } })
  await expect(
    saveDraft(4, {}, form({ section: "source", branch: "next", root_dir: "" })),
  ).rejects.toThrow("redirect:/services/4?tab=settings")
  expect(patch.mock.calls[0]?.[1].body.settings).toEqual({
    ...settings,
    port: 3000,
    source: { ...settings.source, branch: "next", root_dir: "" },
    // An unticked box isn't in the form: the source section owns it.
    auto_deploy: false,
  })
})

test("saveDraft hands back what the API refused", async () => {
  get.mockResolvedValue(service())
  patch.mockResolvedValue({
    error: { errors: { settings: ["port must be between 1 and 65535"] } },
    response: { status: 422 },
  })
  expect(
    await saveDraft(4, {}, form({ section: "networking", port: "0" })),
  ).toEqual({
    errors: { settings: ["port must be between 1 and 65535"] },
    values: { section: "networking", port: "0" },
  })
})

test("applyChanges posts to /apply and goes to the deployment", async () => {
  post.mockResolvedValue({ data: { id: 31 }, response: { status: 201 } })
  await expect(applyChanges(4)).rejects.toThrow("redirect:/deployments/31")
  expect(post).toHaveBeenCalledWith("/api/services/{id}/apply", {
    params: { path: { id: 4 } },
  })
})

test("applyChanges says why it can't deploy", async () => {
  post.mockResolvedValue({
    error: { error: "There are no changes to deploy." },
    response: { status: 409 },
  })
  await expect(applyChanges(4)).rejects.toThrow("redirect:/services/4")
  expect(setFlash).toHaveBeenCalledWith({
    alert: "There are no changes to deploy.",
  })
})

test("rollback goes to the new deployment", async () => {
  post.mockResolvedValue({ data: { id: 40 }, response: { status: 201 } })
  await expect(rollback(4, 12)).rejects.toThrow("redirect:/deployments/40")
  expect(post).toHaveBeenCalledWith("/api/deployments/{id}/rollback", {
    params: { path: { id: 12 } },
  })
})

test("saveVariables merges the table and the pasted .env", async () => {
  put.mockResolvedValue({ response: { status: 204 } })
  await expect(
    saveVariables(
      4,
      {},
      form({
        name: ["PORT_NAME", "", "OLD"],
        value: ["web", "ignored", "1"],
        raw: '# a comment\nOLD=2\nexport TOKEN="a b"\n\n',
      }),
    ),
  ).rejects.toThrow("redirect:/services/4?tab=variables")
  expect(put).toHaveBeenCalledWith("/api/services/{id}/variables", {
    params: { path: { id: 4 } },
    body: { vars: { PORT_NAME: "web", OLD: "2", TOKEN: "a b" } },
  })
})
