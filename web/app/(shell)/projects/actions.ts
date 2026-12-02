"use server"

import { notFound, redirect } from "next/navigation"
import {
  attempt,
  bodyOf,
  field,
  formFailure,
  signInAgain,
  tryAgain,
  type Answer,
  type FormState,
} from "@/lib/api/action"
import { api } from "@/lib/api/server"
import type { components } from "@/lib/api/schema"
import { setFlash } from "@/lib/flash"

type DeployMode = components["schemas"]["DeployMode"]

// The form's fields, all of which a failed submit hands back to the form.
const fields = [
  "name",
  "repo_full_name",
  "default_branch",
  "installation_id",
  "config_globs",
  "direct_commits",
  "deploy_mode",
] as const

type Values = Record<(typeof fields)[number], string>

function valuesOf(form: FormData): Values {
  return Object.fromEntries(
    fields.map((name) => [name, field(form, name)]),
  ) as Values
}

// installationId reads the installation field: null when blank, NaN when it
// is not a whole positive number.
function installationId(value: string): number | null {
  const text = value.trim()
  if (text === "") return null
  const number = /^\d+$/.test(text) ? Number(text) : NaN
  return Number.isSafeInteger(number) && number > 0 ? number : NaN
}

// refusal is what the form shows, without asking the API, for an
// installation ID that is typed but not a whole positive number; null when
// there is nothing to refuse.
function refusal(values: Values): FormState | null {
  if (Number.isNaN(installationId(values.installation_id))) {
    return { errors: { installation_id: ["is not a number"] }, values }
  }
  return null
}

// projectBody is every key of the project's body, a blank one included: the API
// refuses a body that leaves one out. The config paths go as typed; the API
// splits them. The deploy mode is the one key the API may go without, which
// keeps the project's mode: it goes only when the form chose one.
function projectBody(form: FormData, values: Values) {
  return {
    name: values.name,
    repo_full_name: values.repo_full_name,
    default_branch: values.default_branch,
    installation_id: installationId(values.installation_id),
    config_globs: [values.config_globs],
    direct_commits: form.has("direct_commits"),
    ...(values.deploy_mode && {
      deploy_mode: values.deploy_mode as DeployMode,
    }),
  }
}

// checkedId is a bound project ID, which the browser sends back and could
// change: anything but a whole number is a project that isn't there.
function checkedId(id: number): number {
  if (!Number.isSafeInteger(id) || id < 0) notFound()
  return id
}

// buttonFailure is formFailure for a button with no form to show it: anything
// but a 401 or a 404 says to try again on the project's page.
async function buttonFailure(
  result: Answer,
  id: number,
  path: string,
): Promise<never> {
  const status = result?.response.status
  if (status === 401) signInAgain(path)
  if (status === 404) notFound()
  await setFlash({ alert: tryAgain })
  redirect(`/projects/${id}`)
}

// createProject adds a project; the API starts its first sync.
export async function createProject(
  _prev: FormState,
  form: FormData,
): Promise<FormState> {
  const values = valuesOf(form)
  const refused = refusal(values)
  if (refused) return refused
  const result = await attempt(async () =>
    (await api()).POST("/api/projects", {
      body: projectBody(form, values),
    }),
  )
  if (result?.response.status !== 201 || !result.data) {
    return formFailure(result, values, "/projects/new")
  }
  await setFlash({ notice: "Project added. Syncing now." })
  redirect(`/projects/${result.data.id}`)
}

// updateProject replaces the settings of project id; the API syncs again when
// a setting that sync reads changed.
export async function updateProject(
  id: number,
  _prev: FormState,
  form: FormData,
): Promise<FormState> {
  checkedId(id)
  const values = valuesOf(form)
  const refused = refusal(values)
  if (refused) return refused
  const result = await attempt(async () =>
    (await api()).PUT("/api/projects/{id}", {
      params: { path: { id } },
      body: projectBody(form, values),
    }),
  )
  if (result?.response.status !== 200 || !result.data) {
    return formFailure(result, values, `/projects/${id}/edit`)
  }
  await setFlash({
    notice: result.data.resync
      ? "Project saved. Syncing now."
      : "Project saved.",
  })
  redirect(`/projects/${id}`)
}

// removeProject removes project id from Meridian. Nothing in Git changes.
export async function removeProject(id: number): Promise<void> {
  checkedId(id)
  const result = await attempt(async () =>
    (await api()).DELETE("/api/projects/{id}", {
      params: { path: { id } },
    }),
  )
  if (result?.response.status !== 204) {
    return buttonFailure(result, id, `/projects/${id}/edit`)
  }
  await setFlash({ notice: "Project removed. Nothing in Git was changed." })
  redirect("/projects")
}

// syncProject reads project id's repository again now.
export async function syncProject(id: number): Promise<void> {
  checkedId(id)
  const result = await attempt(async () =>
    (await api()).POST("/api/projects/{id}/sync", {
      params: { path: { id } },
    }),
  )
  if (result?.response.status !== 202 || !result.data) {
    return buttonFailure(result, id, `/projects/${id}`)
  }
  await setFlash({ notice: `Syncing ${result.data.repo_full_name}.` })
  redirect(`/projects/${id}`)
}

// proposeWorkflow adds the CI workflow that runs Kaji: a pull request, or a
// commit when the project allows direct commits.
export async function proposeWorkflow(id: number): Promise<void> {
  checkedId(id)
  const result = await attempt(async () =>
    (await api()).POST("/api/projects/{id}/workflow", {
      params: { path: { id } },
    }),
  )
  const status = result?.response.status
  if (status === 401) signInAgain(`/projects/${id}`)
  if (status === 404) notFound()
  if (status === 201 && result?.data) {
    await setFlash({ notice: result.data.notice })
  } else {
    const message = bodyOf(result?.error)?.error
    await setFlash({ alert: typeof message === "string" ? message : tryAgain })
  }
  redirect(`/projects/${id}`)
}
