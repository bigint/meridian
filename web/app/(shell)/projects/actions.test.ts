import { beforeEach, expect, test, vi } from "vitest"

const post = vi.fn()
const put = vi.fn()
const del = vi.fn()
let unreachable = false
const reach =
  (call: (...args: unknown[]) => unknown) =>
  async (...args: unknown[]) => {
    if (unreachable) throw new Error("fetch failed")
    return call(...args)
  }
vi.mock("@/lib/api/server", () => ({
  api: async () => ({
    POST: reach(post),
    PUT: reach(put),
    DELETE: reach(del),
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

import {
  createProject,
  removeProject,
  syncProject,
  updateProject,
} from "./actions"

const tryAgain = "Something went wrong. Try again."

function form(fields: Record<string, string>): FormData {
  const data = new FormData()
  for (const [name, value] of Object.entries(fields)) data.set(name, value)
  return data
}

const typed = {
  name: "Infra",
  repo_full_name: "example/infra",
  default_branch: "main",
  installation_id: "7",
  config_globs: "apps/*.yml, config/*.yml",
  direct_commits: "1",
  deploy_mode: "ci",
}

const sent = {
  name: "Infra",
  repo_full_name: "example/infra",
  default_branch: "main",
  installation_id: 7,
  config_globs: ["apps/*.yml, config/*.yml"],
  direct_commits: true,
  deploy_mode: "ci",
}

const answer = (status: number, data?: unknown, error?: unknown) => ({
  data,
  error,
  response: { status },
})

const atProject = { params: { path: { id: 3 } } }

beforeEach(() => {
  post.mockReset()
  put.mockReset()
  del.mockReset()
  setFlash.mockReset()
  unreachable = false
})

test("createProject sends every field and goes to the project on 201", async () => {
  post.mockResolvedValue(answer(201, { id: 3 }))
  await expect(createProject({}, form(typed))).rejects.toThrow(
    "redirect:/projects/3",
  )
  expect(post).toHaveBeenCalledWith("/api/projects", { body: sent })
  expect(setFlash).toHaveBeenCalledWith({
    notice: "Project added. Syncing now.",
  })
})

test.each([
  ["blank", ""],
  ["only spaces", "  "],
])(
  "createProject sends a null installation when it is %s",
  async (_, installation) => {
    post.mockResolvedValue(answer(201, { id: 3 }))
    const fields = form({ ...typed, installation_id: installation })
    fields.delete("direct_commits") // an unchecked box sends nothing
    await expect(createProject({}, fields)).rejects.toThrow(
      "redirect:/projects/3",
    )
    expect(post).toHaveBeenCalledWith("/api/projects", {
      body: { ...sent, installation_id: null, direct_commits: false },
    })
  },
)

test("createProject sends an installation typed with spaces around it", async () => {
  post.mockResolvedValue(answer(201, { id: 3 }))
  await expect(
    createProject({}, form({ ...typed, installation_id: " 7 " })),
  ).rejects.toThrow("redirect:/projects/3")
  expect(post).toHaveBeenCalledWith("/api/projects", { body: sent })
})

const notWholePositive = [
  ["letters", "abc"],
  ["a fraction", "1.5"],
  ["negative", "-7"],
  ["zero", "0"],
  ["an exponent", "1e3"],
  ["too large to be exact", "9007199254740993"],
]

test.each(notWholePositive)(
  "createProject refuses an installation that is %s without calling the API",
  async (_, installation) => {
    const values = { ...typed, installation_id: installation }
    expect(await createProject({}, form(values))).toEqual({
      errors: { installation_id: ["is not a number"] },
      values,
    })
    expect(post).not.toHaveBeenCalled()
  },
)

test.each(notWholePositive)(
  "updateProject refuses an installation that is %s without calling the API",
  async (_, installation) => {
    const values = { ...typed, installation_id: installation }
    expect(await updateProject(3, {}, form(values))).toEqual({
      errors: { installation_id: ["is not a number"] },
      values,
    })
    expect(put).not.toHaveBeenCalled()
  },
)

test("createProject returns the API's errors on 422 and keeps every field", async () => {
  post.mockResolvedValue(
    answer(422, undefined, {
      errors: { repo_full_name: ["must look like owner/name"] },
    }),
  )
  expect(await createProject({}, form(typed))).toEqual({
    errors: { repo_full_name: ["must look like owner/name"] },
    values: typed,
  })
  expect(setFlash).not.toHaveBeenCalled()
})

test("createProject sends a 401 to sign in, to come back to the form", async () => {
  post.mockResolvedValue(answer(401))
  await expect(createProject({}, form(typed))).rejects.toThrow(
    "redirect:/session/new?return_to=%2Fprojects%2Fnew",
  )
})

test("createProject survives a 500", async () => {
  post.mockResolvedValue(answer(500, undefined, "boom"))
  expect(await createProject({}, form(typed))).toEqual({
    error: tryAgain,
    values: typed,
  })
})

test("createProject survives an unreachable API", async () => {
  unreachable = true
  expect(await createProject({}, form(typed))).toEqual({
    error: tryAgain,
    values: typed,
  })
})

test("updateProject sends every key and says it syncs when resync", async () => {
  put.mockResolvedValue(answer(200, { resync: true }))
  await expect(updateProject(3, {}, form(typed))).rejects.toThrow(
    "redirect:/projects/3",
  )
  expect(put).toHaveBeenCalledWith("/api/projects/{id}", {
    ...atProject,
    body: sent,
  })
  expect(setFlash).toHaveBeenCalledWith({
    notice: "Project saved. Syncing now.",
  })
})

test("updateProject sends every key even when fields are blank", async () => {
  put.mockResolvedValue(answer(200, { resync: false }))
  await expect(updateProject(3, {}, form({}))).rejects.toThrow(
    "redirect:/projects/3",
  )
  expect(put).toHaveBeenCalledWith("/api/projects/{id}", {
    ...atProject,
    body: {
      name: "",
      repo_full_name: "",
      default_branch: "",
      installation_id: null,
      config_globs: [""],
      direct_commits: false,
    },
  })
})

test("both actions send all six required keys from an empty form, and no deploy mode", async () => {
  post.mockResolvedValue(answer(201, { id: 3 }))
  put.mockResolvedValue(answer(200, { resync: false }))
  await expect(createProject({}, form({}))).rejects.toThrow()
  await expect(updateProject(3, {}, form({}))).rejects.toThrow()
  const keys = [
    "config_globs",
    "default_branch",
    "direct_commits",
    "installation_id",
    "name",
    "repo_full_name",
  ]
  for (const call of [post.mock.calls[0], put.mock.calls[0]]) {
    const { body } = call?.[1] as { body: Record<string, unknown> }
    expect(Object.keys(body).sort()).toEqual(keys)
    expect(Object.values(body)).not.toContain(undefined)
  }
})

test("updateProject says only saved without resync", async () => {
  put.mockResolvedValue(answer(200, { resync: false }))
  await expect(updateProject(3, {}, form(typed))).rejects.toThrow(
    "redirect:/projects/3",
  )
  expect(setFlash).toHaveBeenCalledWith({ notice: "Project saved." })
})

test("updateProject returns the API's errors on 422 and keeps every field", async () => {
  put.mockResolvedValue(
    answer(422, undefined, { errors: { name: ["can't be blank"] } }),
  )
  const values = { ...typed, name: "" }
  expect(await updateProject(3, {}, form(values))).toEqual({
    errors: { name: ["can't be blank"] },
    values,
  })
})

test("updateProject sends a 401 to sign in, to come back to the form", async () => {
  put.mockResolvedValue(answer(401))
  await expect(updateProject(3, {}, form(typed))).rejects.toThrow(
    "redirect:/session/new?return_to=%2Fprojects%2F3%2Fedit",
  )
})

test("updateProject is a 404 when the project is gone", async () => {
  put.mockResolvedValue(answer(404, undefined, { error: "Not found." }))
  await expect(updateProject(3, {}, form(typed))).rejects.toThrow("notFound")
})

test("updateProject survives a 500", async () => {
  put.mockResolvedValue(answer(500, undefined, "boom"))
  expect(await updateProject(3, {}, form(typed))).toEqual({
    error: tryAgain,
    values: typed,
  })
})

test("updateProject is a 404 for an ID that is not a project's", async () => {
  await expect(
    updateProject("1/sync" as unknown as number, {}, form(typed)),
  ).rejects.toThrow("notFound")
  expect(put).not.toHaveBeenCalled()
})

test("removeProject goes to the list on 204", async () => {
  del.mockResolvedValue(answer(204))
  await expect(removeProject(3)).rejects.toThrow("redirect:/projects")
  expect(del).toHaveBeenCalledWith("/api/projects/{id}", atProject)
  expect(setFlash).toHaveBeenCalledWith({
    notice: "Project removed. Nothing in Git was changed.",
  })
})

test("removeProject sends a 401 to sign in, to come back to the form", async () => {
  del.mockResolvedValue(answer(401))
  await expect(removeProject(3)).rejects.toThrow(
    "redirect:/session/new?return_to=%2Fprojects%2F3%2Fedit",
  )
})

test("removeProject is a 404 when the project is gone", async () => {
  del.mockResolvedValue(answer(404, undefined, { error: "Not found." }))
  await expect(removeProject(3)).rejects.toThrow("notFound")
})

test("removeProject says to try again and goes back to the project on a 500", async () => {
  del.mockResolvedValue(answer(500, undefined, "boom"))
  await expect(removeProject(3)).rejects.toThrow("redirect:/projects/3")
  expect(setFlash).toHaveBeenCalledWith({ alert: tryAgain })
})

test("removeProject survives an unreachable API", async () => {
  unreachable = true
  await expect(removeProject(3)).rejects.toThrow("redirect:/projects/3")
  expect(setFlash).toHaveBeenCalledWith({ alert: tryAgain })
})

test("syncProject names the repository and goes to the project on 202", async () => {
  post.mockResolvedValue(answer(202, { repo_full_name: "example/infra" }))
  await expect(syncProject(3)).rejects.toThrow("redirect:/projects/3")
  expect(post).toHaveBeenCalledWith("/api/projects/{id}/sync", atProject)
  expect(setFlash).toHaveBeenCalledWith({
    notice: "Syncing example/infra.",
  })
})

test("syncProject sends a 401 to sign in, to come back to the project", async () => {
  post.mockResolvedValue(answer(401))
  await expect(syncProject(3)).rejects.toThrow(
    "redirect:/session/new?return_to=%2Fprojects%2F3",
  )
})

test("syncProject is a 404 when the project is gone", async () => {
  post.mockResolvedValue(answer(404, undefined, { error: "Not found." }))
  await expect(syncProject(3)).rejects.toThrow("notFound")
})

test("syncProject says to try again and goes back to the project on a 500", async () => {
  post.mockResolvedValue(answer(500, undefined, "boom"))
  await expect(syncProject(3)).rejects.toThrow("redirect:/projects/3")
  expect(setFlash).toHaveBeenCalledWith({ alert: tryAgain })
})

test("updateProject sends the deploy mode chosen", async () => {
  put.mockResolvedValue(answer(200, { resync: false }))
  await expect(
    updateProject(3, {}, form({ ...typed, deploy_mode: "nodes" })),
  ).rejects.toThrow("redirect:/projects/3")
  expect(put).toHaveBeenCalledWith("/api/projects/{id}", {
    ...atProject,
    body: { ...sent, deploy_mode: "nodes" },
  })
})

test("updateProject shows the deploy mode's error and keeps the choice", async () => {
  const refused = "Set MERIDIAN_SECRETS_KEY before deploying with nodes."
  put.mockResolvedValue(
    answer(422, undefined, { errors: { deploy_mode: [refused] } }),
  )
  const values = { ...typed, deploy_mode: "nodes" }
  expect(await updateProject(3, {}, form(values))).toEqual({
    errors: { deploy_mode: [refused] },
    values,
  })
})
