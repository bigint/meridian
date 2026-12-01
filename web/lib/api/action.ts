import { redirect } from "next/navigation"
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
