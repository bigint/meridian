"use server"

import { notFound, redirect } from "next/navigation"
import {
  attempt,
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

// setServerRole gives server id a role: node, build or none (""). Only the
// build server keeps the SSH settings Meridian reaches it with.
export async function setServerRole(
  id: number,
  _prev: FormState,
  form: FormData,
): Promise<FormState> {
  if (!Number.isSafeInteger(id) || id < 0) notFound()
  const values = {
    role: field(form, "role"),
    ssh_address: field(form, "ssh_address"),
    ssh_user: field(form, "ssh_user"),
    ssh_port: field(form, "ssh_port"),
  }
  const build = values.role === "build"
  const port = values.ssh_port.trim()
  const sshPort = port === "" ? null : Number(port)
  if (build && sshPort !== null && !Number.isSafeInteger(sshPort)) {
    return { errors: { ssh_port: ["is not a whole number"] }, values }
  }
  const result = await attempt(async () =>
    (await api()).PUT("/api/servers/{id}/role", {
      params: { path: { id } },
      body: build
        ? {
            role: values.role,
            ssh_address: values.ssh_address.trim(),
            ssh_user: values.ssh_user.trim() || null,
            ssh_port: sshPort,
          }
        : { role: values.role },
    }),
  )
  if (result?.response.status !== 204) {
    return formFailure(result, values, `/servers/${id}`)
  }
  await setFlash({ notice: "Role saved." })
  redirect(`/servers/${id}`)
}

// acceptHostKey forgets the build server's pinned host key, so the next
// build pins the key it finds.
export async function acceptHostKey(id: number): Promise<void> {
  if (!Number.isSafeInteger(id) || id < 0) notFound()
  const result = await attempt(async () =>
    (await api()).POST("/api/servers/{id}/host-key/accept", {
      params: { path: { id } },
    }),
  )
  const status = result?.response.status
  if (status === 401) signInAgain(`/servers/${id}`)
  if (status === 404) notFound()
  await setFlash(
    status === 204
      ? { notice: "The next build pins the server's new host key." }
      : { alert: tryAgain },
  )
  redirect(`/servers/${id}`)
}
