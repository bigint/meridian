import { beforeEach, expect, test, vi } from "vitest"
import { answer, form, problems } from "@/test/api"
import { createJoinLine, locateServer, removeServer } from "./changes"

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

const roles = (...picked: string[]) => form({ role: picked })

test("createJoinLine sends the ticked roles and hands the line back once", async () => {
  const line = {
    command: "curl … --token meridian_join_x",
    expires_at: "2026-12-03T11:00:00Z",
  }
  api.POST.mockResolvedValue(answer(201, line))
  expect(await createJoinLine(roles("node", "builder"))).toEqual(line)
  expect(api.POST).toHaveBeenCalledWith("/api/join-tokens", {
    body: { roles: ["node", "builder"] },
  })
})

test("createJoinLine asks for a role before calling the API", async () => {
  expect(await problems(createJoinLine(roles()))).toEqual({
    errors: { roles: ["pick at least one role"] },
  })
  expect(api.POST).not.toHaveBeenCalled()
})

test("removeServer deletes the server", async () => {
  api.DELETE.mockResolvedValue(answer(204))
  await removeServer(7)
  expect(api.DELETE).toHaveBeenCalledWith("/api/servers/{id}", {
    params: { path: { id: 7 } },
  })
})

test("locateServer sends the coordinates, and null for a blank one", async () => {
  api.PUT.mockResolvedValue(answer(204))
  await locateServer(7, form({ latitude: "1.35", longitude: " " }))
  expect(api.PUT).toHaveBeenCalledWith("/api/servers/{id}/location", {
    params: { path: { id: 7 } },
    body: { latitude: 1.35, longitude: null },
  })
})
