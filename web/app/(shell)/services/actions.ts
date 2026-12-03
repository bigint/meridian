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

type Settings = components["schemas"]["ServiceSettings"]
type Policy = components["schemas"]["ServiceRestart"]["policy"]

// checked is a bound ID, which the browser sends back and could change:
// anything but a whole number is a thing that isn't there.
function checked(id: number): number {
  if (!Number.isSafeInteger(id) || id < 0) notFound()
  return id
}

// failed flashes why a button's call didn't work and goes back to path. A
// 401 goes to sign in; a 404 is not found.
async function failed(result: Answer, path: string): Promise<never> {
  const status = result?.response.status
  if (status === 401) signInAgain(path)
  if (status === 404) notFound()
  const message = bodyOf(result?.error)?.error
  await setFlash({ alert: typeof message === "string" ? message : tryAgain })
  redirect(path)
}

// The fields each Settings section edits. A section's form sends only its
// own, so saving one section never undoes what another one staged.
const sections = {
  source: ["branch", "root_dir", "image", "auto_deploy"],
  build: ["build_command", "start_command"],
  networking: ["port"],
  deploy: ["health_path", "restart_policy", "max_retries"],
} as const

type Section = keyof typeof sections

// whole reads a whole number field: NaN when it isn't one.
function whole(value: string): number {
  const text = value.trim()
  return /^\d+$/.test(text) ? Number(text) : NaN
}

// edited is base with what a section's form says laid over it.
function edited(
  base: Settings,
  section: Section,
  form: FormData,
): Settings | Record<string, string[]> {
  const next: Settings = {
    ...base,
    source: { ...base.source },
    restart: { ...base.restart },
  }
  // A text field the form doesn't have keeps its value.
  const text = (name: string): string | undefined =>
    form.has(name) ? field(form, name).trim() : undefined
  switch (section) {
    case "source":
      if (next.source.kind === "image") {
        next.source.image = text("image") ?? next.source.image
      } else {
        next.source.branch = text("branch") ?? next.source.branch
        next.source.root_dir = text("root_dir") ?? next.source.root_dir
        // An unticked box isn't sent at all.
        next.auto_deploy = form.has("auto_deploy")
      }
      return next
    case "build":
      next.build_command = text("build_command") ?? next.build_command
      next.start_command = text("start_command") ?? next.start_command
      return next
    case "networking": {
      const port = whole(field(form, "port"))
      if (Number.isNaN(port)) return { port: ["is not a number"] }
      next.port = port
      return next
    }
    case "deploy": {
      next.health_path = text("health_path") ?? next.health_path
      next.restart.policy =
        (text("restart_policy") as Policy | undefined) ?? next.restart.policy
      if (form.has("max_retries")) {
        const retries = whole(field(form, "max_retries"))
        if (Number.isNaN(retries)) return { max_retries: ["is not a number"] }
        next.restart.max_retries = retries
      }
      return next
    }
  }
}

// saveDraft stages one Settings section of service id. It reads the service
// first and lays the section over its draft (or its settings), so only what
// the form edits changes. Nothing deploys until the changes are applied.
export async function saveDraft(
  id: number,
  _prev: FormState,
  form: FormData,
): Promise<FormState> {
  checked(id)
  const path = `/services/${id}?tab=settings`
  const raw = field(form, "section")
  if (!(raw in sections)) return { error: tryAgain }
  const section = raw as Section
  const values: Record<string, string> = { section }
  for (const name of sections[section]) {
    if (form.has(name)) values[name] = field(form, name)
  }

  const current = await attempt(async () =>
    (await api()).GET("/api/services/{id}", { params: { path: { id } } }),
  )
  if (current?.response.status !== 200 || !current.data) {
    return formFailure(current, values, path)
  }
  const base = current.data.draft ?? current.data.settings
  const settings = edited(base, section, form)
  if (!("source" in settings)) return { errors: settings, values }

  const result = await attempt(async () =>
    (await api()).PATCH("/api/services/{id}/draft", {
      params: { path: { id } },
      body: { settings: settings as Settings },
    }),
  )
  if (result?.response.status !== 204) {
    return formFailure(result, values, path)
  }
  await setFlash({ notice: "Staged. Deploy the changes to apply them." })
  redirect(path)
}

// discardDraft drops service id's staged settings.
export async function discardDraft(id: number): Promise<void> {
  checked(id)
  const result = await attempt(async () =>
    (await api()).DELETE("/api/services/{id}/draft", {
      params: { path: { id } },
    }),
  )
  if (result?.response.status !== 204) await failed(result, `/services/${id}`)
  await setFlash({ notice: "Discarded the staged settings." })
  redirect(`/services/${id}`)
}

// applyChanges deploys service id's staged changes, with a build when they
// need one, and opens the deployment.
export async function applyChanges(id: number): Promise<void> {
  checked(id)
  const result = await attempt(async () =>
    (await api()).POST("/api/services/{id}/apply", {
      params: { path: { id } },
    }),
  )
  if (result?.response.status !== 201 || !result.data) {
    await failed(result, `/services/${id}`)
  }
  redirect(`/deployments/${result!.data!.id}`)
}

// redeploy deploys service id again as it is set, and opens the deployment.
export async function redeploy(id: number): Promise<void> {
  checked(id)
  const result = await attempt(async () =>
    (await api()).POST("/api/services/{id}/redeploy", {
      params: { path: { id } },
    }),
  )
  if (result?.response.status !== 201 || !result.data) {
    await failed(result, `/services/${id}`)
  }
  redirect(`/deployments/${result!.data!.id}`)
}

// rollback deploys deployment id of service serviceId again, with its image,
// settings and variables, and opens the new deployment. Meridian pauses
// auto-deploy, so the next push can't undo it.
export async function rollback(serviceId: number, id: number): Promise<void> {
  checked(serviceId)
  checked(id)
  const result = await attempt(async () =>
    (await api()).POST("/api/deployments/{id}/rollback", {
      params: { path: { id } },
    }),
  )
  if (result?.response.status !== 201 || !result.data) {
    await failed(result, `/services/${serviceId}`)
  }
  redirect(`/deployments/${result!.data!.id}`)
}

// cancelDeployment stops a queued or building deployment, then goes back to
// its service's page, or with no service to the deployment's own page.
export async function cancelDeployment(
  id: number,
  serviceId: number | null,
): Promise<void> {
  checked(id)
  const back =
    serviceId === null
      ? `/deployments/${id}`
      : `/services/${checked(serviceId)}`
  const result = await attempt(async () =>
    (await api()).POST("/api/deployments/{id}/cancel", {
      params: { path: { id } },
    }),
  )
  if (result?.response.status !== 200) await failed(result, back)
  await setFlash({ notice: `Deployment ${id} cancelled.` })
  redirect(back)
}

// resumeAutoDeploy turns deploying on push back on after a rollback.
export async function resumeAutoDeploy(id: number): Promise<void> {
  checked(id)
  const result = await attempt(async () =>
    (await api()).POST("/api/services/{id}/auto-deploy", {
      params: { path: { id } },
      body: { paused: false },
    }),
  )
  if (result?.response.status !== 204) await failed(result, `/services/${id}`)
  await setFlash({ notice: "Auto-deploy is on. The next push deploys." })
  redirect(`/services/${id}`)
}

// dotenv reads pasted .env lines: NAME=value, with an optional export and
// optional quotes. Blank lines and # comments are skipped.
function dotenv(text: string): Record<string, string> | string[] {
  const vars: Record<string, string> = {}
  const problems: string[] = []
  text.split(/\r?\n/).forEach((line, i) => {
    const trimmed = line.trim()
    if (trimmed === "" || trimmed.startsWith("#")) return
    const at = trimmed.indexOf("=")
    if (at <= 0) {
      problems.push(`line ${i + 1} has no NAME=value`)
      return
    }
    const name = trimmed
      .slice(0, at)
      .replace(/^export\s+/, "")
      .trim()
    let value = trimmed.slice(at + 1).trim()
    const quote = value[0]
    if (
      value.length >= 2 &&
      (quote === '"' || quote === "'") &&
      value.endsWith(quote)
    ) {
      value = value.slice(1, -1)
    }
    vars[name] = value
  })
  return problems.length > 0 ? problems : vars
}

// saveVariables replaces service id's variables with the table's rows, then
// what was pasted as .env on top. A row with no name is dropped. They deploy
// with the next apply.
export async function saveVariables(
  id: number,
  _prev: FormState,
  form: FormData,
): Promise<FormState> {
  checked(id)
  const path = `/services/${id}?tab=variables`
  const raw = field(form, "raw")
  const names = form.getAll("name")
  const values = form.getAll("value")
  const vars: Record<string, string> = {}
  names.forEach((name, i) => {
    const value = values[i]
    if (typeof name !== "string" || name.trim() === "") return
    vars[name.trim()] = typeof value === "string" ? value : ""
  })
  const pasted = dotenv(raw)
  // Values never go back to the form: only the pasted text, which the
  // person typed a moment ago.
  if (Array.isArray(pasted)) return { errors: { raw: pasted }, values: { raw } }
  Object.assign(vars, pasted)

  const result = await attempt(async () =>
    (await api()).PUT("/api/services/{id}/variables", {
      params: { path: { id } },
      body: { vars },
    }),
  )
  if (result?.response.status !== 204) {
    return formFailure(result, { raw }, path)
  }
  await setFlash({
    notice: "Variables saved. Deploy the changes to apply them.",
  })
  redirect(path)
}

// deleteService deletes service id of project projectId; Meridian removes it
// from its node.
export async function deleteService(
  id: number,
  projectId: number,
): Promise<void> {
  checked(id)
  checked(projectId)
  const result = await attempt(async () =>
    (await api()).DELETE("/api/services/{id}", { params: { path: { id } } }),
  )
  if (result?.response.status !== 204) await failed(result, `/services/${id}`)
  await setFlash({
    notice: "Service deleted. Meridian removes it from its node.",
  })
  redirect(`/projects/${projectId}`)
}
