"use server"

import { redirect } from "next/navigation"
import {
  attempt,
  bodyOf,
  field,
  formFailure,
  tryAgain,
  type FormState,
} from "@/lib/api/action"
import { api, relaySessionCookie } from "@/lib/api/server"
import { setFlash } from "@/lib/flash"
import { safeReturnTo } from "@/lib/return-to"

// The fields a failed submit hands back to the form. A secret stays out: the
// state is sent to the browser and kept there.
const kept = ["name", "email_address"] as const

function keptValues(form: FormData): Record<string, string> {
  const values: Record<string, string> = {}
  for (const name of kept) {
    if (form.has(name)) values[name] = field(form, name)
  }
  return values
}

// signIn signs the person in and sends them back to the page that asked.
export async function signIn(
  _prev: FormState,
  form: FormData,
): Promise<FormState> {
  const result = await attempt(async () =>
    (await api()).POST("/api/session", {
      body: {
        email_address: field(form, "email_address"),
        password: field(form, "password"),
      },
    }),
  )
  if (!result || result.response.status !== 204) {
    const message = bodyOf(result?.error)?.error
    return {
      error: typeof message === "string" ? message : tryAgain,
      values: keptValues(form),
    }
  }
  const { response } = result
  await relaySessionCookie(response)
  redirect(safeReturnTo(field(form, "return_to")))
}

// firstRun creates the first user and signs them in.
export async function firstRun(
  _prev: FormState,
  form: FormData,
): Promise<FormState> {
  const result = await attempt(async () =>
    (await api()).POST("/api/first_run", {
      body: {
        setup_code: field(form, "setup_code"),
        name: field(form, "name"),
        email_address: field(form, "email_address"),
        password: field(form, "password"),
      },
    }),
  )
  // 409: someone else got there first, and first run is closed.
  if (result?.response.status === 409) redirect("/")
  if (!result || result.response.status !== 201) {
    return formFailure(result, keptValues(form), "/first_run")
  }
  const { response } = result
  await relaySessionCookie(response)
  await setFlash({ notice: "Welcome. Create a project to begin." })
  redirect("/projects")
}

// acceptInvite makes the invited person's account and signs them in. A used,
// withdrawn or expired invite says so; nothing else in the form is wrong.
export async function acceptInvite(
  _prev: FormState,
  form: FormData,
): Promise<FormState> {
  const result = await attempt(async () =>
    (await api()).POST("/api/invites/accept", {
      body: {
        token: field(form, "token"),
        name: field(form, "name"),
        password: field(form, "password"),
      },
    }),
  )
  if (result?.response.status === 410) {
    const message = bodyOf(result.error)?.error
    return {
      error: typeof message === "string" ? message : tryAgain,
      values: keptValues(form),
    }
  }
  if (!result || result.response.status !== 201) {
    return formFailure(result, keptValues(form), "/")
  }
  await relaySessionCookie(result.response)
  await setFlash({ notice: "Welcome to Meridian." })
  redirect("/")
}
