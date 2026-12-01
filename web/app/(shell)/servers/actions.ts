"use server"

import { notFound, redirect } from "next/navigation"
import { attempt, field, formFailure, type FormState } from "@/lib/api/action"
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
