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

// What the token form shows: the token once, right after it was made.
export type TokenState = FormState & { token?: string }

// createToken makes an agent token and hands it back to the form, once.
// Meridian keeps only its digest.
export async function createToken(
  _prev: TokenState,
  form: FormData,
): Promise<TokenState> {
  const values = { label: field(form, "label") }
  const result = await attempt(async () =>
    (await api()).POST("/api/agent_tokens", {
      body: { label: values.label, fleet: form.has("fleet") },
    }),
  )
  if (result?.response.status !== 201 || !result.data) {
    return formFailure(result, values, "/agents")
  }
  return { token: result.data.token }
}

// revokeToken revokes token id; agents using it are refused from now on.
export async function revokeToken(id: number): Promise<void> {
  if (!Number.isSafeInteger(id) || id < 0) notFound()
  const result = await attempt(async () =>
    (await api()).DELETE("/api/agent_tokens/{id}", {
      params: { path: { id } },
    }),
  )
  const status = result?.response.status
  if (status === 401) signInAgain("/agents")
  if (status === 404) notFound()
  await setFlash(
    status === 204
      ? { notice: "Revoked. Agents using it are refused from now on." }
      : { alert: tryAgain },
  )
  redirect("/agents")
}
