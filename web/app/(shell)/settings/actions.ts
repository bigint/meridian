"use server"

import { redirect } from "next/navigation"
import { attempt, field, formFailure, type FormState } from "@/lib/api/action"
import { api } from "@/lib/api/server"
import { setFlash } from "@/lib/flash"

const path = "/settings"

// coordinate reads a number field: null when blank, NaN when not a number.
function coordinate(value: string): number | null {
  const text = value.trim()
  return text === "" ? null : Number(text)
}

// saveAccount saves where Meridian runs.
export async function saveAccount(
  _prev: FormState,
  form: FormData,
): Promise<FormState> {
  const values = {
    location_name: field(form, "location_name"),
    latitude: field(form, "latitude"),
    longitude: field(form, "longitude"),
  }
  const latitude = coordinate(values.latitude)
  const longitude = coordinate(values.longitude)
  const errors: Record<string, string[]> = {}
  if (latitude !== null && !Number.isFinite(latitude)) {
    errors.latitude = ["is not a number"]
  }
  if (longitude !== null && !Number.isFinite(longitude)) {
    errors.longitude = ["is not a number"]
  }
  if (Object.keys(errors).length > 0) return { errors, values }

  const result = await attempt(async () =>
    (await api()).PUT("/api/settings/account", {
      body: { location_name: values.location_name, latitude, longitude },
    }),
  )
  if (result?.response.status !== 204) return formFailure(result, values, path)
  await setFlash({ notice: "Settings saved." })
  redirect(path)
}

// saveUser saves the signed-in person's name, email address and password. The
// password goes to the API and nowhere else: it is not kept in the values.
export async function saveUser(
  _prev: FormState,
  form: FormData,
): Promise<FormState> {
  const values = {
    name: field(form, "name"),
    email_address: field(form, "email_address"),
  }
  const result = await attempt(async () =>
    (await api()).PUT("/api/settings/user", {
      body: { ...values, password: field(form, "password") },
    }),
  )
  if (result?.response.status !== 204) return formFailure(result, values, path)
  await setFlash({ notice: "Account saved." })
  redirect(path)
}
