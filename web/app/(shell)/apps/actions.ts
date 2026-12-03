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

// The switches of an app's builds, each saved on its own.
export type BuildSwitch = "build_on_push" | "deploy_on_push"

// setBuildSettings turns one of the app's switches on or off: a checked box
// is on. It sends only that switch, so the other stays as it is (and Deploy
// on push stays paused by a roll back when only Build on push changes).
export async function setBuildSettings(
  id: number,
  name: BuildSwitch,
  form: FormData,
): Promise<void> {
  checkedId(id)
  if (name !== "build_on_push" && name !== "deploy_on_push") notFound()
  const on = form.get(name) !== null
  const result = await attempt(async () =>
    (await api()).PUT("/api/apps/{id}/build-settings", {
      params: { path: { id } },
      body:
        name === "build_on_push"
          ? { build_on_push: on }
          : { deploy_on_push: on },
    }),
  )
  return whenDone(result, id, "Switch saved.")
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

// rebuildBuild queues one of the app's failed or cancelled builds again, at
// its commit.
export async function rebuildBuild(id: number, buildId: number): Promise<void> {
  checkedId(id)
  checkedId(buildId)
  const result = await attempt(async () =>
    (await api()).POST("/api/builds/{id}/rebuild", {
      params: { path: { id: buildId } },
    }),
  )
  return whenDone(result, id, "Build queued again.")
}
