"use server"

import { notFound, redirect } from "next/navigation"
import { attempt, bodyOf, field, signInAgain, tryAgain } from "@/lib/api/action"
import { api } from "@/lib/api/server"
import { setFlash } from "@/lib/flash"

function checkedId(id: number): number {
  if (!Number.isSafeInteger(id) || id < 0) notFound()
  return id
}

type Done = {
  data?: { notice: string }
  error?: unknown
  response: { status: number }
} | null

// finish shows how it went on the secrets page. A value is never put in the
// flash, the URL or a log: only the API's own words are.
async function finish(
  result: Done,
  ok: number,
  anchor: string,
): Promise<never> {
  const status = result?.response.status
  if (status === 401) signInAgain("/secrets")
  if (status === ok && result?.data) {
    await setFlash({ notice: result.data.notice })
    redirect(`/secrets#${anchor}`)
  }
  const message = bodyOf(result?.error)?.error
  await setFlash({ alert: typeof message === "string" ? message : tryAgain })
  redirect("/secrets")
}

// addSecret adds a name to project id, and sets it when a value was typed.
export async function addSecret(
  projectId: number,
  form: FormData,
): Promise<void> {
  checkedId(projectId)
  const value = field(form, "secret_value")
  const result = await attempt(async () =>
    (await api()).POST("/api/projects/{id}/secrets", {
      params: { path: { id: projectId } },
      body: { name: field(form, "name"), ...(value ? { value } : {}) },
    }),
  )
  return finish(result, 201, `project-${projectId}`)
}

// setSecret sets or rotates secret id's value. It is sent once.
export async function setSecret(
  id: number,
  projectId: number,
  form: FormData,
): Promise<void> {
  checkedId(id)
  const result = await attempt(async () =>
    (await api()).PUT("/api/secrets/{id}", {
      params: { path: { id } },
      body: { value: field(form, "secret_value") },
    }),
  )
  return finish(result, 200, `project-${checkedId(projectId)}`)
}
