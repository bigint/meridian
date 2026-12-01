"use server"

import { notFound, redirect } from "next/navigation"
import {
  attempt,
  bodyOf,
  field,
  signInAgain,
  tryAgain,
  type FormState,
} from "@/lib/api/action"
import { api } from "@/lib/api/server"
import { setFlash } from "@/lib/flash"

type Answer = { response: { status: number }; error?: unknown } | null

// The form's fields, all of which a failed submit hands back to the form.
const fields = [
  "name",
  "repo_full_name",
  "default_branch",
  "installation_id",
  "config_globs",
  "direct_commits",
] as const

type Values = Record<(typeof fields)[number], string>

function valuesOf(form: FormData): Values {
  return Object.fromEntries(
    fields.map((name) => [name, field(form, name)]),
  ) as Values
}

// wholeNumber reads the installation field: null when blank or not a whole
// number.
function wholeNumber(value: string): number | null {
  const text = value.trim()
  const number = /^\d+$/.test(text) ? Number(text) : NaN
  return Number.isSafeInteger(number) ? number : null
}

// projectBody is every key of the project's body, a blank one included: the API
// refuses a body that leaves one out. The config paths go as typed; the API
// splits them.
function projectBody(form: FormData, values: Values) {
  return {
    name: values.name,
    repo_full_name: values.repo_full_name,
    default_branch: values.default_branch,
    installation_id: wholeNumber(values.installation_id),
    config_globs: [values.config_globs],
    direct_commits: form.has("direct_commits"),
  }
}

// checkedId is a bound project ID, which the browser sends back and could
// change: anything but a whole number is a project that isn't there.
function checkedId(id: number): number {
  if (!Number.isSafeInteger(id) || id < 0) notFound()
  return id
}

// failure turns a form's failed API answer into what the form shows: a 401
// goes to sign in, to come back to path; a 404 is not found; a 422 hands back
// its field errors with every field kept.
function failure(
  result: Answer,
  values: Record<string, string>,
  path: string,
): FormState {
  const status = result?.response.status
  if (status === 401) signInAgain(path)
  if (status === 404) notFound()
  const errors = bodyOf(result?.error)?.errors
  if (
    status === 422 &&
    typeof errors === "object" &&
    errors !== null &&
    Object.keys(errors).length > 0
  ) {
    return { errors: errors as Record<string, string[]>, values }
  }
  return { error: tryAgain, values }
}

// buttonFailure is failure for a button with no form to show it: anything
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
  const result = await attempt(async () =>
    (await api()).POST("/api/projects", {
      body: projectBody(form, values),
    }),
  )
  if (result?.response.status !== 201 || !result.data) {
    return failure(result, values, "/projects/new")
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
  const result = await attempt(async () =>
    (await api()).PUT("/api/projects/{id}", {
      params: { path: { id } },
      body: projectBody(form, values),
    }),
  )
  if (result?.response.status !== 200 || !result.data) {
    return failure(result, values, `/projects/${id}/edit`)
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
