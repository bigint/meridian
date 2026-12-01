import { beforeEach, expect, test, vi } from "vitest"

const put = vi.fn()
let unreachable = false
vi.mock("@/lib/api/server", () => ({
  api: async () => ({
    PUT: async (...args: unknown[]) => {
      if (unreachable) throw new Error("fetch failed")
      return put(...args)
    },
  }),
}))
vi.mock("next/navigation", () => ({
  redirect: (url: string) => {
    throw new Error(`redirect:${url}`)
  },
}))
const setFlash = vi.fn()
vi.mock("@/lib/flash", () => ({
  setFlash: (...args: unknown[]) => setFlash(...args),
}))

import { saveAccount, saveUser } from "./actions"

const tryAgain = "Something went wrong. Try again."

function form(fields: Record<string, string>): FormData {
  const data = new FormData()
  for (const [name, value] of Object.entries(fields)) data.set(name, value)
  return data
}

const ok = { response: new Response(null, { status: 204 }) }

beforeEach(() => {
  put.mockReset()
  setFlash.mockReset()
  unreachable = false
})

test("saveAccount sends the place and the coordinates as numbers", async () => {
  put.mockResolvedValue(ok)
  await expect(
    saveAccount(
      {},
      form({
        location_name: "Singapore",
        latitude: "1.35",
        longitude: "103.82",
      }),
    ),
  ).rejects.toThrow("redirect:/settings")
  expect(put).toHaveBeenCalledWith("/api/settings/account", {
    body: { location_name: "Singapore", latitude: 1.35, longitude: 103.82 },
  })
  expect(setFlash).toHaveBeenCalledWith({ notice: "Settings saved." })
})

test("saveAccount sends null for a blank coordinate", async () => {
  put.mockResolvedValue(ok)
  await expect(
    saveAccount(
      {},
      form({ location_name: "Singapore", latitude: "", longitude: " " }),
    ),
  ).rejects.toThrow("redirect:/settings")
  expect(put).toHaveBeenCalledWith("/api/settings/account", {
    body: { location_name: "Singapore", latitude: null, longitude: null },
  })
})

test("saveAccount refuses a coordinate that is not a number", async () => {
  const values = { location_name: "Singapore", latitude: "abc", longitude: "" }
  expect(await saveAccount({}, form(values))).toEqual({
    errors: { latitude: ["is not a number"] },
    values,
  })
  expect(put).not.toHaveBeenCalled()
})

test("saveAccount returns the API's errors on 422", async () => {
  put.mockResolvedValue({
    response: { status: 422 },
    error: { errors: { latitude: ["must be between -90 and 90"] } },
  })
  const values = { location_name: "", latitude: "95", longitude: "" }
  expect(await saveAccount({}, form(values))).toEqual({
    errors: { latitude: ["must be between -90 and 90"] },
    values,
  })
})

test("saveAccount sends a 401 to sign in", async () => {
  put.mockResolvedValue({ response: { status: 401 } })
  await expect(saveAccount({}, form({ location_name: "x" }))).rejects.toThrow(
    "redirect:/session/new?return_to=%2Fsettings",
  )
})

test("saveAccount survives an unreachable API", async () => {
  unreachable = true
  const values = { location_name: "x", latitude: "", longitude: "" }
  expect(await saveAccount({}, form(values))).toEqual({
    error: tryAgain,
    values,
  })
})

test("saveUser returns the errors and keeps no password", async () => {
  put.mockResolvedValue({
    response: { status: 422 },
    error: { errors: { password: ["is too short"] } },
  })
  const result = await saveUser(
    {},
    form({
      name: "Ada",
      email_address: "ada@example.com",
      password: "hunter2-secret",
    }),
  )
  expect(result).toEqual({
    errors: { password: ["is too short"] },
    values: { name: "Ada", email_address: "ada@example.com" },
  })
  expect(JSON.stringify(result)).not.toContain("hunter2-secret")
})

test("saveUser sets the notice and redirects on 204", async () => {
  put.mockResolvedValue(ok)
  await expect(
    saveUser(
      {},
      form({ name: "Ada", email_address: "ada@example.com", password: "" }),
    ),
  ).rejects.toThrow("redirect:/settings")
  expect(put).toHaveBeenCalledWith("/api/settings/user", {
    body: { name: "Ada", email_address: "ada@example.com", password: "" },
  })
  expect(setFlash).toHaveBeenCalledWith({ notice: "Account saved." })
})

test("saveUser survives a 500", async () => {
  put.mockResolvedValue({ response: { status: 500 }, error: "boom" })
  expect(
    await saveUser({}, form({ name: "Ada", email_address: "a@example.com" })),
  ).toEqual({
    error: tryAgain,
    values: { name: "Ada", email_address: "a@example.com" },
  })
})

test("saveAccount treats a 422 with no errors as a failure to retry", async () => {
  put.mockResolvedValue({ response: { status: 422 }, error: { errors: {} } })
  const values = { location_name: "x", latitude: "", longitude: "" }
  expect(await saveAccount({}, form(values))).toEqual({
    error: tryAgain,
    values,
  })
})
