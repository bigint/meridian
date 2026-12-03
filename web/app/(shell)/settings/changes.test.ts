import { beforeEach, expect, test, vi } from "vitest"
import { tryAgain } from "@/lib/api/action"
import { isStatus } from "@/lib/api/client"
import { answer, form, problems } from "@/test/api"
import { saveAccount, saveUser } from "./changes"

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

test("saveAccount sends the place and the coordinates as numbers", async () => {
  api.PUT.mockResolvedValue(answer(204))
  await saveAccount(
    form({ location_name: "Singapore", latitude: "1.35", longitude: "103.82" }),
  )
  expect(api.PUT).toHaveBeenCalledWith("/api/settings/account", {
    body: { location_name: "Singapore", latitude: 1.35, longitude: 103.82 },
  })
})

test("saveAccount sends null for a blank coordinate", async () => {
  api.PUT.mockResolvedValue(answer(204))
  await saveAccount(
    form({ location_name: "Singapore", latitude: "", longitude: " " }),
  )
  expect(api.PUT).toHaveBeenCalledWith("/api/settings/account", {
    body: { location_name: "Singapore", latitude: null, longitude: null },
  })
})

test("saveAccount refuses a coordinate that is not a number", async () => {
  expect(
    await problems(
      saveAccount(
        form({ location_name: "Singapore", latitude: "abc", longitude: "" }),
      ),
    ),
  ).toEqual({ errors: { latitude: ["is not a number"] } })
  expect(api.PUT).not.toHaveBeenCalled()
})

test("saveAccount returns the API's errors on 422", async () => {
  api.PUT.mockResolvedValue(
    answer(422, { errors: { latitude: ["must be between -90 and 90"] } }),
  )
  expect(
    await problems(
      saveAccount(form({ location_name: "", latitude: "95", longitude: "" })),
    ),
  ).toEqual({ errors: { latitude: ["must be between -90 and 90"] } })
})

test("saveAccount fails with the 401 the query client sends to sign in", async () => {
  api.PUT.mockResolvedValue(answer(401))
  const error = await saveAccount(form({ location_name: "x" })).catch(
    (e: unknown) => e,
  )
  expect(isStatus(error, 401)).toBe(true)
})

test("saveAccount survives an unreachable API", async () => {
  api.PUT.mockRejectedValue(new TypeError("fetch failed"))
  expect(
    await problems(
      saveAccount(form({ location_name: "x", latitude: "", longitude: "" })),
    ),
  ).toEqual({ error: tryAgain })
})

test("saveUser returns the errors, with no password in them", async () => {
  api.PUT.mockResolvedValue(
    answer(422, { errors: { password: ["is too short"] } }),
  )
  const shown = await problems(
    saveUser(
      form({
        name: "Ada",
        email_address: "ada@example.com",
        password: "hunter2-secret",
      }),
    ),
  )
  expect(shown).toEqual({ errors: { password: ["is too short"] } })
  expect(JSON.stringify(shown)).not.toContain("hunter2-secret")
})

test("saveUser sends the name, the email address and the password", async () => {
  api.PUT.mockResolvedValue(answer(204))
  await saveUser(
    form({ name: "Ada", email_address: "ada@example.com", password: "" }),
  )
  expect(api.PUT).toHaveBeenCalledWith("/api/settings/user", {
    body: { name: "Ada", email_address: "ada@example.com", password: "" },
  })
})

test("saveUser survives a 500", async () => {
  api.PUT.mockResolvedValue(answer(500, "boom"))
  expect(
    await problems(
      saveUser(form({ name: "Ada", email_address: "a@example.com" })),
    ),
  ).toEqual({ error: tryAgain })
})

test("saveAccount treats a 422 with no errors as a failure to retry", async () => {
  api.PUT.mockResolvedValue(answer(422, { errors: {} }))
  expect(
    await problems(
      saveAccount(form({ location_name: "x", latitude: "", longitude: "" })),
    ),
  ).toEqual({ error: tryAgain })
})
