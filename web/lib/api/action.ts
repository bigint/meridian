import { notFound, redirect } from "next/navigation"
import { safeReturnTo } from "@/lib/return-to"

// What every form's Server Action hands back to its form.
export type FormState = {
  error?: string
  errors?: Record<string, string[]>
  // What the form shows again after a failed submit: only the fields the
  // action keeps, never a password or a setup code.
  values?: Record<string, string>
}

export const tryAgain = "Something went wrong. Try again."

// field reads a text field of the form, or "" when it is missing or a file.
export function field(form: FormData, name: string): string {
  const value = form.get(name)
  return typeof value === "string" ? value : ""
}

// attempt runs an API call and returns its result, or null when the API is
// unreachable. Only the call is inside the try: redirect() works by throwing.
export async function attempt<T>(call: () => Promise<T>): Promise<T | null> {
  try {
    return await call()
  } catch {
    return null
  }
}

// bodyOf returns an error body that is a JSON object, or null: openapi-fetch
// hands back the raw text of a body that isn't JSON.
export function bodyOf(error: unknown): Record<string, unknown> | null {
  return typeof error === "object" && error !== null
    ? (error as Record<string, unknown>)
    : null
}

// signInAgain sends the person to sign in, to come back to path.
export function signInAgain(path: string): never {
  redirect(`/session/new?return_to=${encodeURIComponent(safeReturnTo(path))}`)
}

// An API call's answer, as attempt returns it: null when the API was
// unreachable.
export type Answer = { response: { status: number }; error?: unknown } | null

// formFailure turns a form's failed API answer into what the form shows: a
// 401 goes to sign in, to come back to path; a 404 is not found; a 422 with
// field errors hands them back; anything else says to try again. Every kept
// value goes back to the form either way.
export function formFailure(
  result: Answer,
  values: Record<string, string>,
  path: string,
): FormState {
  const status = result?.response.status
  if (status === 401) signInAgain(path)
  if (status === 404) notFound()
  const errors = bodyOf(result?.error)?.errors
  if (
    status === 422 &&
    typeof errors === "object" &&
    errors !== null &&
    Object.keys(errors).length > 0
  ) {
    return { errors: errors as Record<string, string[]>, values }
  }
  return { error: tryAgain, values }
}
