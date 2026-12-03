"use server"

import { notFound, redirect } from "next/navigation"
import {
  attempt,
  bodyOf,
  field,
  signInAgain,
  tryAgain,
  type Answer,
} from "@/lib/api/action"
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

// finish shows how an action ended on the app's page: its notice, or why
// it was refused.
async function finish(result: Done, id: number): Promise<never> {
  const status = result?.response.status
  if (status === 401) signInAgain(`/apps/${id}`)
  if (status === 201 && result?.data) {
    await setFlash({ notice: result.data.notice })
  } else {
    const message = bodyOf((result as Answer)?.error)?.error
    await setFlash({ alert: typeof message === "string" ? message : tryAgain })
  }
  redirect(`/apps/${id}`)
}

// deployApp commits a version to the app's version file; CI deploys it.
export async function deployApp(id: number, form: FormData): Promise<void> {
  checkedId(id)
  const version = field(form, "version")
  const result = await attempt(async () =>
    (await api()).POST("/api/apps/{id}/deploys", {
      params: { path: { id } },
      body: { version },
    }),
  )
  return finish(result, id)
}

// rollBack reverts the newest release's commit.
export async function rollBack(id: number, releaseId: number): Promise<void> {
  checkedId(id)
  checkedId(releaseId)
  const result = await attempt(async () =>
    (await api()).POST("/api/apps/{id}/rollbacks", {
      params: { path: { id } },
      body: { release_id: releaseId },
    }),
  )
  return finish(result, id)
}

// redeploy runs the deploy workflow again for the version in the file.
export async function redeploy(id: number): Promise<void> {
  checkedId(id)
  const result = await attempt(async () =>
    (await api()).POST("/api/apps/{id}/redeploy", { params: { path: { id } } }),
  )
  return finish(result, id)
}

// whenDone shows how an action that answers 204 ended on the app's page:
// notice, or the API's reason it refused.
async function whenDone(
  result: Answer,
  id: number,
  notice: string,
): Promise<never> {
  const status = result?.response.status
  if (status === 401) signInAgain(`/apps/${id}`)
  if (status === 204) {
    await setFlash({ notice })
  } else {
    const message = bodyOf(result?.error)?.error
    await setFlash({ alert: typeof message === "string" ? message : tryAgain })
  }
  redirect(`/apps/${id}`)
}

// setBuildSettings saves the app's Build on push and Deploy on push
// switches: a checked box is on.
export async function setBuildSettings(
  id: number,
  form: FormData,
): Promise<void> {
  checkedId(id)
  const result = await attempt(async () =>
    (await api()).PUT("/api/apps/{id}/build-settings", {
      params: { path: { id } },
      body: {
        build_on_push: form.get("build_on_push") !== null,
        deploy_on_push: form.get("deploy_on_push") !== null,
      },
    }),
  )
  return whenDone(result, id, "Switches saved.")
}

// cancelBuild stops one of the app's queued or running builds.
export async function cancelBuild(id: number, buildId: number): Promise<void> {
  checkedId(id)
  checkedId(buildId)
  const result = await attempt(async () =>
    (await api()).POST("/api/builds/{id}/cancel", {
      params: { path: { id: buildId } },
    }),
  )
  return whenDone(result, id, "Build cancelled.")
}
