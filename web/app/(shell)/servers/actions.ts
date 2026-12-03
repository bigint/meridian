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
import { setFlash } from "@/lib/flash"

// coordinate reads a latitude or longitude field: null when blank, NaN when
// it is not a number.
function coordinate(value: string): number | null {
  const text = value.trim()
  if (text === "") return null
  const number = Number(text)
  return Number.isFinite(number) ? number : NaN
}

// locateServer places server id on the map; blank fields take it off.
export async function locateServer(
  id: number,
  _prev: FormState,
  form: FormData,
): Promise<FormState> {
  if (!Number.isSafeInteger(id) || id < 0) notFound()
  const values = {
    latitude: field(form, "latitude"),
    longitude: field(form, "longitude"),
  }
  const latitude = coordinate(values.latitude)
  const longitude = coordinate(values.longitude)
  const errors: Record<string, string[]> = {}
  if (Number.isNaN(latitude)) errors.latitude = ["is not a number"]
  if (Number.isNaN(longitude)) errors.longitude = ["is not a number"]
  if (Object.keys(errors).length > 0) return { errors, values }

  const result = await attempt(async () =>
    (await api()).PUT("/api/servers/{id}/location", {
      params: { path: { id } },
      body: { latitude, longitude },
    }),
  )
  if (result?.response.status !== 204) {
    return formFailure(result, values, `/servers/${id}`)
  }
  await setFlash({ notice: "Location saved." })
  redirect(`/servers/${id}`)
}

type Role = "control" | "builder" | "node"
const roleNames: Role[] = ["control", "builder", "node"]

// What the Add server form shows: the join line once, right after it was
// made.
export type JoinLineState = FormState & { command?: string; expiresAt?: string }

// createJoinLine makes a one-time join token for the ticked roles and hands
// back the line that installs and joins a server with it.
export async function createJoinLine(
  _prev: JoinLineState,
  form: FormData,
): Promise<JoinLineState> {
  const roles = form
    .getAll("role")
    .filter((r): r is Role => roleNames.includes(r as Role))
  if (roles.length === 0) {
    return { errors: { roles: ["pick at least one role"] } }
  }
  const result = await attempt(async () =>
    (await api()).POST("/api/join-tokens", { body: { roles } }),
  )
  if (result?.response.status !== 201 || !result.data) {
    return formFailure(result, {}, "/servers/add")
  }
  return { command: result.data.command, expiresAt: result.data.expires_at }
}

// removeServer takes server id out: its tokens stop working and it leaves
// the mesh.
export async function removeServer(id: number): Promise<void> {
  if (!Number.isSafeInteger(id) || id < 0) notFound()
  const result = await attempt(async () =>
    (await api()).DELETE("/api/servers/{id}", { params: { path: { id } } }),
  )
  const status = result?.response.status
  if (status === 401) signInAgain(`/servers/${id}`)
  if (status === 404) notFound()
  if (status !== 204) {
    const message = bodyOf(result?.error)?.error
    await setFlash({ alert: typeof message === "string" ? message : tryAgain })
    redirect(`/servers/${id}`)
  }
  await setFlash({ notice: "Server removed. Its tokens no longer work." })
  redirect("/servers")
}
