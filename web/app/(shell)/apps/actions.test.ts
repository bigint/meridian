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

import { cancelBuild, setBuildSettings } from "./actions"

const answer = (status: number, error?: unknown) => ({
  error,
  response: { status },
})

beforeEach(() => {
  post.mockReset()
  put.mockReset()
  setFlash.mockReset()
})

test("setBuildSettings sends a checked box as on and a missing one as off", async () => {
  put.mockResolvedValue(answer(204))
  const data = new FormData()
  data.set("build_on_push", "1")
  await expect(setBuildSettings(3, data)).rejects.toThrow("redirect:/apps/3")
  expect(put).toHaveBeenCalledWith("/api/apps/{id}/build-settings", {
    params: { path: { id: 3 } },
    body: { build_on_push: true, deploy_on_push: false },
  })
  expect(setFlash).toHaveBeenCalledWith({ notice: "Switches saved." })
})

test("setBuildSettings shows why the API refused", async () => {
  const refused = "Set meridian.source before turning Build on push on."
  put.mockResolvedValue(answer(422, { error: refused }))
  await expect(setBuildSettings(3, new FormData())).rejects.toThrow(
    "redirect:/apps/3",
  )
  expect(setFlash).toHaveBeenCalledWith({ alert: refused })
})

test("cancelBuild cancels the build and goes back to the app", async () => {
  post.mockResolvedValue(answer(204))
  await expect(cancelBuild(3, 9)).rejects.toThrow("redirect:/apps/3")
  expect(post).toHaveBeenCalledWith("/api/builds/{id}/cancel", {
    params: { path: { id: 9 } },
  })
  expect(setFlash).toHaveBeenCalledWith({ notice: "Build cancelled." })
})

test("cancelBuild says when the build already ended", async () => {
  post.mockResolvedValue(answer(409, { error: "The build already ended." }))
  await expect(cancelBuild(3, 9)).rejects.toThrow("redirect:/apps/3")
  expect(setFlash).toHaveBeenCalledWith({ alert: "The build already ended." })
})
