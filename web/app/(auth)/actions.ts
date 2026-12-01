"use server"

import { redirect } from "next/navigation"
import { api, relaySessionCookie } from "@/lib/api/server"
import { safeReturnTo } from "@/lib/return-to"

export type FormState = {
  error?: string
  errors?: Record<string, string[]>
  values?: Record<string, string>
}

// field reads a text field of the form, or "" when it is missing or a file.
function field(form: FormData, name: string): string {
  const value = form.get(name)
  return typeof value === "string" ? value : ""
}

const tryAgain = "Something went wrong. Try again."

// attempt runs an API call and returns its result, or null when the API is
// unreachable. Only the call is inside the try: redirect() works by throwing.
async function attempt<T>(call: () => Promise<T>): Promise<T | null> {
  try {
    return await call()
  } catch {
    return null
  }
}

// bodyOf returns an error body that is a JSON object, or null: openapi-fetch
// hands back the raw text of a body that isn't JSON.
function bodyOf(error: unknown): Record<string, unknown> | null {
  return typeof error === "object" && error !== null
    ? (error as Record<string, unknown>)
    : null
}

// signIn signs the person in and sends them back to the page that asked.
export async function signIn(
  _prev: FormState,
  form: FormData,
): Promise<FormState> {
  const email = field(form, "email_address")
  const result = await attempt(async () =>
    (await api()).POST("/api/session", {
      body: { email_address: email, password: field(form, "password") },
    }),
  )
  if (!result || result.response.status !== 204) {
    const message = bodyOf(result?.error)?.error
    return {
      error: typeof message === "string" ? message : tryAgain,
      values: { email_address: email },
    }
  }
  const { response } = result
  await relaySessionCookie(response)
  redirect(safeReturnTo(field(form, "return_to")))
}

// firstRun creates the one user and signs them in.
export async function firstRun(
  _prev: FormState,
  form: FormData,
): Promise<FormState> {
  const values = {
    setup_code: field(form, "setup_code"),
    name: field(form, "name"),
    email_address: field(form, "email_address"),
  }
  const result = await attempt(async () =>
    (await api()).POST("/api/first_run", {
      body: { ...values, password: field(form, "password") },
    }),
  )
  // 409: someone else got there first, and first run is closed.
  if (result?.response.status === 409) redirect("/")
  if (!result || result.response.status !== 201) {
    const errors = bodyOf(result?.error)?.errors
    if (typeof errors === "object" && errors !== null) {
      return { errors: errors as Record<string, string[]>, values }
    }
    return { error: tryAgain, values }
  }
  const { response } = result
  await relaySessionCookie(response)
  redirect("/")
}
