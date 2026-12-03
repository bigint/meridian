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

const path = "/settings/people"

// What the invite form shows: the link once, right after it was made.
export type InviteState = FormState & { url?: string; email?: string }

// createInvite makes an invite and hands its link back to the form, once.
// Meridian keeps only its digest and sends no email.
export async function createInvite(
  _prev: InviteState,
  form: FormData,
): Promise<InviteState> {
  const values = { email: field(form, "email") }
  const result = await attempt(async () =>
    (await api()).POST("/api/invites", { body: { email: values.email } }),
  )
  if (result?.response.status !== 201 || !result.data) {
    return formFailure(result, values, path)
  }
  return { url: result.data.url, email: values.email }
}

// after flashes what a delete said and goes back to the People page.
async function after(
  result: { response: { status: number }; error?: unknown } | null,
  done: string,
): Promise<never> {
  const status = result?.response.status
  if (status === 401) signInAgain(path)
  if (status === 404) notFound()
  const message = bodyOf(result?.error)?.error
  await setFlash(
    status === 204
      ? { notice: done }
      : { alert: typeof message === "string" ? message : tryAgain },
  )
  redirect(path)
}

// withdrawInvite stops invite id's link from working.
export async function withdrawInvite(id: number): Promise<void> {
  if (!Number.isSafeInteger(id) || id < 0) notFound()
  const result = await attempt(async () =>
    (await api()).DELETE("/api/invites/{id}", { params: { path: { id } } }),
  )
  await after(result, "Invite withdrawn. Its link no longer works.")
}

// removePerson removes user id and signs them out everywhere.
export async function removePerson(id: number): Promise<void> {
  if (!Number.isSafeInteger(id) || id < 0) notFound()
  const result = await attempt(async () =>
    (await api()).DELETE("/api/users/{id}", { params: { path: { id } } }),
  )
  await after(result, "Removed. They are signed out everywhere.")
}
