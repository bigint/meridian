"use server"

import {
  attempt,
  bodyOf,
  field,
  formFailure,
  type FormState,
} from "@/lib/api/action"
import { api } from "@/lib/api/server"
import type { components } from "@/lib/api/schema"

export type DraftState = FormState & {
  proposed?: components["schemas"]["AppProposed"]
}

const fields = [
  "project_id",
  "service",
  "source_repo",
  "image",
  "kind",
  "hostname",
  "label_selector",
  "destination",
  "app_port",
  "registry",
  "version",
] as const

// proposeApp checks the draft with Kaji's config rules and proposes it. What
// it became, or what's wrong with it, goes back to the form.
export async function proposeApp(
  _prev: DraftState,
  form: FormData,
): Promise<DraftState> {
  const values: Record<string, string> = Object.fromEntries(
    fields.map((name) => [name, field(form, name)]),
  )
  const serverIds = form
    .getAll("server_ids")
    .map((v) => Number(v))
    .filter((n) => Number.isSafeInteger(n) && n > 0)
  values.server_ids = serverIds.join(",")
  const project = Number(values.project_id)
  const result = await attempt(async () =>
    (await api()).POST("/api/apps/new", {
      body: {
        project_id: Number.isSafeInteger(project) ? project : 0,
        service: values.service ?? "",
        source_repo: values.source_repo ?? "",
        image: values.image ?? "",
        kind: values.kind ?? "",
        hostname: values.hostname ?? "",
        server_ids: serverIds,
        label_selector: values.label_selector ?? "",
        destination: values.destination ?? "",
        app_port: values.app_port ?? "",
        registry: values.registry ?? "",
        version: values.version ?? "",
      },
    }),
  )
  if (result?.response.status === 201 && result.data)
    return { proposed: result.data }
  if (result?.response.status === 502) {
    const message = bodyOf(result.error)?.error
    if (typeof message === "string") return { error: message, values }
  }
  return formFailure(result, values, "/apps/new")
}
