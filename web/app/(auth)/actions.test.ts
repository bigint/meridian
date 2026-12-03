import { beforeEach, expect, test, vi } from "vitest"

const post = vi.fn()
// Set to make the API unreachable: fetch rejects. (A throwing vi.fn is
// reported by vitest as a failure even when the code under test catches it.)
let unreachable = false
vi.mock("@/lib/api/server", () => ({
  api: async () => ({
    POST: async (...args: unknown[]) => {
      if (unreachable) throw new Error("fetch failed")
      return post(...args)
    },
  }),
  relaySessionCookie: vi.fn(),
}))
// redirect works by throwing; the stand-in throws a value the tests can read.
vi.mock("next/navigation", () => ({
  redirect: (url: string) => {
    throw new Error(`redirect:${url}`)
  },
}))

const setFlash = vi.fn()
vi.mock("@/lib/flash", () => ({
  setFlash: (...args: unknown[]) => setFlash(...args),
}))

import { acceptInvite, firstRun, signIn } from "./actions"

const tryAgain = "Something went wrong. Try again."

function form(fields: Record<string, string>): FormData {
  const data = new FormData()
  for (const [name, value] of Object.entries(fields)) data.set(name, value)
  return data
}

const signInForm = () =>
  form({ email_address: "ada@example.com", password: "x", return_to: "/a" })
const firstRunForm = () =>
  form({
    setup_code: "code",
    name: "Ada",
    email_address: "ada@example.com",
    password: "short",
  })

beforeEach(() => {
  post.mockReset()
  setFlash.mockReset()
  unreachable = false
})

test("signIn redirects to the page that asked on 204", async () => {
  post.mockResolvedValue({ response: new Response(null, { status: 204 }) })
  await expect(signIn({}, signInForm())).rejects.toThrow("redirect:/a")
})

test.each([
  ["a plain-text 502", { response: { status: 502 }, error: "Bad Gateway" }],
])("signIn survives %s", async (_, result) => {
  post.mockResolvedValue(result)
  expect(await signIn({}, signInForm())).toEqual({
    error: tryAgain,
    values: { email_address: "ada@example.com" },
  })
})

test("signIn survives an unreachable API", async () => {
  unreachable = true
  expect(await signIn({}, signInForm())).toEqual({
    error: tryAgain,
    values: { email_address: "ada@example.com" },
  })
})

test.each([
  [429, "Try again later."],
  [401, "Try another email address or password."],
])("signIn shows the API's error on %i", async (status, message) => {
  post.mockResolvedValue({ response: { status }, error: { error: message } })
  expect(await signIn({}, signInForm())).toEqual({
    error: message,
    values: { email_address: "ada@example.com" },
  })
})

// The setup code and the password are never handed back to the browser.
const values = {
  name: "Ada",
  email_address: "ada@example.com",
}

test.each([["a plain-text 500", { response: { status: 500 }, error: "oops" }]])(
  "firstRun survives %s",
  async (_, result) => {
    post.mockResolvedValue(result)
    expect(await firstRun({}, firstRunForm())).toEqual({
      error: tryAgain,
      values,
    })
  },
)

test("firstRun survives an unreachable API", async () => {
  unreachable = true
  expect(await firstRun({}, firstRunForm())).toEqual({
    error: tryAgain,
    values,
  })
})

test("firstRun returns the field errors on 422", async () => {
  const errors = { password: ["is too short (minimum is 12 characters)"] }
  post.mockResolvedValue({ response: { status: 422 }, error: { errors } })
  expect(await firstRun({}, firstRunForm())).toEqual({ errors, values })
})

test.each([
  [
    "a 422 with empty errors",
    { response: { status: 422 }, error: { errors: {} } },
  ],
  [
    "field errors on a 400",
    { response: { status: 400 }, error: { errors: { name: ["x"] } } },
  ],
])("firstRun says to try again on %s", async (_, result) => {
  post.mockResolvedValue(result)
  expect(await firstRun({}, firstRunForm())).toEqual({
    error: tryAgain,
    values,
  })
})

test("firstRun sets a welcome notice and lands on /projects on 201", async () => {
  post.mockResolvedValue({ response: new Response(null, { status: 201 }) })
  await expect(firstRun({}, firstRunForm())).rejects.toThrow(
    "redirect:/projects",
  )
  expect(setFlash).toHaveBeenCalledWith({
    notice: "Welcome. Create a project to begin.",
  })
})

test("firstRun goes to / when first run is already closed (409)", async () => {
  post.mockResolvedValue({ response: { status: 409 }, error: { error: "x" } })
  await expect(firstRun({}, firstRunForm())).rejects.toThrow("redirect:/")
})

test("firstRun sends every field to the API but hands back no secret", async () => {
  post.mockResolvedValue({ response: { status: 500 }, error: "oops" })
  const state = await firstRun({}, firstRunForm())
  expect(post).toHaveBeenCalledWith("/api/first_run", {
    body: {
      setup_code: "code",
      name: "Ada",
      email_address: "ada@example.com",
      password: "short",
    },
  })
  expect(state.values).not.toHaveProperty("setup_code")
  expect(state.values).not.toHaveProperty("password")
})

test("signIn hands back no password", async () => {
  post.mockResolvedValue({ response: { status: 401 }, error: { error: "x" } })
  const state = await signIn({}, signInForm())
  expect(state.values).toEqual({ email_address: "ada@example.com" })
})

const inviteForm = () =>
  form({ token: "tok", name: "Grace", password: "another long password" })

test("acceptInvite signs the new person in and opens the board", async () => {
  post.mockResolvedValue({ response: new Response(null, { status: 201 }) })
  await expect(acceptInvite({}, inviteForm())).rejects.toThrow("redirect:/")
  expect(post).toHaveBeenCalledWith("/api/invites/accept", {
    body: { token: "tok", name: "Grace", password: "another long password" },
  })
})

test("acceptInvite says why a used or expired invite no longer works", async () => {
  post.mockResolvedValue({
    response: { status: 410 },
    error: { error: "This invite has been used, withdrawn or has expired." },
  })
  expect(await acceptInvite({}, inviteForm())).toEqual({
    error: "This invite has been used, withdrawn or has expired.",
    values: { name: "Grace" },
  })
})
