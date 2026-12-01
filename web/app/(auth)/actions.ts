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

// signIn signs the person in and sends them back to the page that asked.
export async function signIn(
  _prev: FormState,
  form: FormData,
): Promise<FormState> {
  const email = field(form, "email_address")
  const { response, error } = await (
    await api()
  ).POST("/api/session", {
    body: { email_address: email, password: field(form, "password") },
  })
  if (response.status !== 204) {
    return {
      error: error && "error" in error ? error.error : tryAgain,
      values: { email_address: email },
    }
  }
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
  const { response, error } = await (
    await api()
  ).POST("/api/first_run", {
    body: { ...values, password: field(form, "password") },
  })
  // 409: someone else got there first, and first run is closed.
  if (response.status === 409) redirect("/")
  if (response.status !== 201) {
    if (error && "errors" in error) return { errors: error.errors, values }
    return { error: tryAgain, values }
  }
  await relaySessionCookie(response)
  redirect("/")
}
