import { beforeEach, expect, test, vi } from "vitest"
import { tryAgain } from "@/lib/api/action"
import { isStatus } from "@/lib/api/client"
import { answer, form, problems } from "@/test/api"
import { firstRun, signIn } from "./changes"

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

const signInForm = () =>
  form({ email_address: "ada@example.com", password: "x", return_to: "/a" })
const firstRunForm = () =>
  form({
    setup_code: "code",
    name: "Ada",
    email_address: "ada@example.com",
    password: "short",
  })

test("signIn sends the email address and the password, nothing else", async () => {
  api.POST.mockResolvedValue(answer(204))
  await signIn(signInForm())
  expect(api.POST).toHaveBeenCalledWith("/api/session", {
    body: { email_address: "ada@example.com", password: "x" },
  })
})

test.each([["a plain-text 502", answer(502, "Bad Gateway")]])(
  "signIn survives %s",
  async (_, result) => {
    api.POST.mockResolvedValue(result)
    expect(await problems(signIn(signInForm()))).toEqual({ error: tryAgain })
  },
)

test("signIn survives an unreachable API", async () => {
  api.POST.mockRejectedValue(new TypeError("fetch failed"))
  expect(await problems(signIn(signInForm()))).toEqual({ error: tryAgain })
})

test.each([
  [429, "Try again later."],
  [401, "Try another email address or password."],
])("signIn shows the API's error on %i", async (status, message) => {
  api.POST.mockResolvedValue(answer(status, { error: message }))
  expect(await problems(signIn(signInForm()))).toEqual({ error: message })
})

test.each([["a plain-text 500", answer(500, "oops")]])(
  "firstRun survives %s",
  async (_, result) => {
    api.POST.mockResolvedValue(result)
    expect(await problems(firstRun(firstRunForm()))).toEqual({
      error: tryAgain,
    })
  },
)

test("firstRun survives an unreachable API", async () => {
  api.POST.mockRejectedValue(new TypeError("fetch failed"))
  expect(await problems(firstRun(firstRunForm()))).toEqual({
    error: tryAgain,
  })
})

test("firstRun returns the field errors on 422", async () => {
  const errors = { password: ["is too short (minimum is 12 characters)"] }
  api.POST.mockResolvedValue(answer(422, { errors }))
  expect(await problems(firstRun(firstRunForm()))).toEqual({ errors })
})

test.each([
  ["a 422 with empty errors", answer(422, { errors: {} })],
  ["field errors on a 400", answer(400, { errors: { name: ["x"] } })],
])("firstRun says to try again on %s", async (_, result) => {
  api.POST.mockResolvedValue(result)
  expect(await problems(firstRun(firstRunForm()))).toEqual({
    error: tryAgain,
  })
})

test("firstRun tells a closed first run (409) apart", async () => {
  api.POST.mockResolvedValue(answer(409, { error: "x" }))
  const error = await firstRun(firstRunForm()).catch((e: unknown) => e)
  expect(isStatus(error, 409)).toBe(true)
})

test("firstRun sends every field to the API", async () => {
  api.POST.mockResolvedValue(answer(201))
  await firstRun(firstRunForm())
  expect(api.POST).toHaveBeenCalledWith("/api/first_run", {
    body: {
      setup_code: "code",
      name: "Ada",
      email_address: "ada@example.com",
      password: "short",
    },
  })
})
