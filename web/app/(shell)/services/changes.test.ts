import { beforeEach, expect, test, vi } from "vitest"
import { answer, form, problems } from "@/test/api"
import { applyChanges, rollback, saveDraft, saveVariables } from "./changes"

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

const service = (draft: unknown = null) =>
  answer(200, { id: 4, settings, draft })

test("saveDraft sends only the edited settings, over the settings", async () => {
  api.GET.mockResolvedValue(service())
  api.PATCH.mockResolvedValue(answer(204))
  await saveDraft(
    4,
    form({
      section: "deploy",
      health_path: "/health",
      restart_policy: "always",
      max_retries: "0",
    }),
  )
  expect(api.GET).toHaveBeenCalledWith("/api/services/{id}", {
    params: { path: { id: 4 } },
  })
  expect(api.PATCH).toHaveBeenCalledWith("/api/services/{id}/draft", {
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
  api.GET.mockResolvedValue(service({ ...settings, port: 3000 }))
  api.PATCH.mockResolvedValue(answer(204))
  await saveDraft(4, form({ section: "source", branch: "next", root_dir: "" }))
  expect(api.PATCH.mock.calls[0]?.[1].body.settings).toEqual({
    ...settings,
    port: 3000,
    source: { ...settings.source, branch: "next", root_dir: "" },
    // An unticked box isn't in the form: the source section owns it.
    auto_deploy: false,
  })
})

test("saveDraft hands back what the API refused", async () => {
  api.GET.mockResolvedValue(service())
  api.PATCH.mockResolvedValue(
    answer(422, { errors: { settings: ["port must be between 1 and 65535"] } }),
  )
  expect(
    await problems(saveDraft(4, form({ section: "networking", port: "0" }))),
  ).toEqual({ errors: { settings: ["port must be between 1 and 65535"] } })
})

test("applyChanges posts to /apply and answers with the deployment", async () => {
  api.POST.mockResolvedValue(answer(201, { id: 31 }))
  expect(await applyChanges(4)).toEqual({ id: 31 })
  expect(api.POST).toHaveBeenCalledWith("/api/services/{id}/apply", {
    params: { path: { id: 4 } },
  })
})

test("applyChanges says why it can't deploy", async () => {
  api.POST.mockResolvedValue(
    answer(409, { error: "There are no changes to deploy." }),
  )
  expect(await problems(applyChanges(4))).toEqual({
    error: "There are no changes to deploy.",
  })
})

test("rollback answers with the new deployment", async () => {
  api.POST.mockResolvedValue(answer(201, { id: 40 }))
  expect(await rollback(12)).toEqual({ id: 40 })
  expect(api.POST).toHaveBeenCalledWith("/api/deployments/{id}/rollback", {
    params: { path: { id: 12 } },
  })
})

test("saveVariables saves the table's rows, nothing else", async () => {
  api.PUT.mockResolvedValue(answer(204))
  await saveVariables(
    4,
    form({
      name: ["PORT_NAME", "", "OLD"],
      value: ["web", "ignored", "1"],
      raw: "OLD=2",
    }),
  )
  expect(api.PUT).toHaveBeenCalledWith("/api/services/{id}/variables", {
    params: { path: { id: 4 } },
    body: { vars: { PORT_NAME: "web", OLD: "1" } },
  })
})
