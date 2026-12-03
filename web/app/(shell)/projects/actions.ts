"use server"

import { notFound, redirect } from "next/navigation"
import {
  attempt,
  bodyOf,
  field,
  formFailure,
  signInAgain,
  tryAgain,
  type FormState,
} from "@/lib/api/action"
import { api } from "@/lib/api/server"
import type { components } from "@/lib/api/schema"
import { setFlash } from "@/lib/flash"

type Source = components["schemas"]["ServiceSource"]

// checked is a bound ID, which the browser sends back and could change:
// anything but a whole number is a project that isn't there.
function checked(id: number): number {
  if (!Number.isSafeInteger(id) || id < 0) notFound()
  return id
}

// createProject makes a project and opens it.
export async function createProject(
  _prev: FormState,
  form: FormData,
): Promise<FormState> {
  const values = { name: field(form, "name").trim() }
  const result = await attempt(async () =>
    (await api()).POST("/api/projects", { body: { name: values.name } }),
  )
  if (result?.response.status !== 201 || !result.data) {
    return formFailure(result, values, "/projects")
  }
  await setFlash({ notice: "Project made. Add its first service." })
  redirect(`/projects/${result.data.id}`)
}

// deleteProject deletes project id and its services; Meridian removes them
// from their nodes.
export async function deleteProject(id: number): Promise<void> {
  checked(id)
  const result = await attempt(async () =>
    (await api()).DELETE("/api/projects/{id}", { params: { path: { id } } }),
  )
  const status = result?.response.status
  if (status === 401) signInAgain(`/projects/${id}`)
  if (status === 404) notFound()
  if (status !== 204) {
    const message = bodyOf(result?.error)?.error
    await setFlash({ alert: typeof message === "string" ? message : tryAgain })
    redirect(`/projects/${id}`)
  }
  await setFlash({ notice: "Project deleted, with its services." })
  redirect("/projects")
}

// repoChoice reads the repository picker's value, "<installation>:<owner/name>".
// Installation 0 is a repository read with GITHUB_TOKEN, not through the App.
function repoChoice(value: string): { installation: number; repo: string } {
  const at = value.indexOf(":")
  const installation = at > 0 ? Number(value.slice(0, at)) : NaN
  return Number.isSafeInteger(installation) && installation >= 0
    ? { installation, repo: value.slice(at + 1) }
    : { installation: 0, repo: "" }
}

// serviceInput reads the new-service form: a GitHub repo or an image.
function serviceInput(form: FormData): {
  kind: "repo" | "image"
  values: Record<string, string>
  source: Source
} {
  const kind = field(form, "kind") === "image" ? "image" : "repo"
  const values: Record<string, string> = {
    kind,
    name: field(form, "name").trim(),
  }
  if (kind === "image") {
    values.image = field(form, "image").trim()
    return { kind, values, source: { kind, image: values.image } }
  }
  values.repo = field(form, "repo")
  values.branch = field(form, "branch").trim()
  values.root_dir = field(form, "root_dir").trim()
  const { installation, repo } = repoChoice(values.repo)
  return {
    kind,
    values,
    source: {
      kind,
      repo,
      branch: values.branch,
      root_dir: values.root_dir,
      installation_id: installation,
    },
  }
}

// addService makes the service in project projectId and opens it, or
// returns what went wrong.
async function addService(
  projectId: number,
  input: ReturnType<typeof serviceInput>,
  path: string,
  undo?: () => Promise<void>,
): Promise<FormState> {
  const { kind, values, source } = input
  const result = await attempt(async () =>
    (await api()).POST("/api/projects/{id}/services", {
      params: { path: { id: projectId } },
      body: { name: values.name, source },
    }),
  )
  const status = result?.response.status
  if (status !== 201 || !result?.data) {
    await undo?.()
    const message = bodyOf(result?.error)?.error
    if (status === 502 && typeof message === "string") {
      return { error: message, values }
    }
    return formFailure(result, values, path)
  }
  await setFlash({
    notice:
      kind === "image"
        ? "Service made. Meridian is deploying it."
        : "Service made. Meridian is building it.",
  })
  redirect(`/services/${result.data.id}`)
}

// createService makes a service in project projectId from a GitHub repo or
// an image, which queues its first deployment, and opens it.
export async function createService(
  projectId: number,
  _prev: FormState,
  form: FormData,
): Promise<FormState> {
  checked(projectId)
  const input = serviceInput(form)
  return addService(
    projectId,
    input,
    `/projects/${projectId}/new?source=${input.kind}`,
  )
}

// launchService starts a new project from a GitHub repo or an image: a
// project named after the service, holding it. If the service can't be
// made, the empty project is taken back so a retry can use the name.
export async function launchService(
  _prev: FormState,
  form: FormData,
): Promise<FormState> {
  const input = serviceInput(form)
  const path = `/projects/new?source=${input.kind}`
  const made = await attempt(async () =>
    (await api()).POST("/api/projects", { body: { name: input.values.name } }),
  )
  if (made?.response.status !== 201 || !made.data) {
    return formFailure(made, input.values, path)
  }
  const id = made.data.id
  return addService(id, input, path, async () => {
    await attempt(async () =>
      (await api()).DELETE("/api/projects/{id}", { params: { path: { id } } }),
    )
  })
}

// branchesOf lists a repository's branches for the branch picker, or null
// when GitHub didn't answer.
export async function branchesOf(
  repo: string,
  installation: number,
): Promise<string[] | null> {
  const [owner, name, ...rest] = repo.split("/")
  if (!owner || !name || rest.length > 0) return null
  const result = await attempt(async () =>
    (await api()).GET("/api/github/repos/{owner}/{repo}/branches", {
      params: {
        path: { owner, repo: name },
        query: { installation_id: installation || undefined },
      },
    }),
  )
  return result?.data?.branches ?? null
}
