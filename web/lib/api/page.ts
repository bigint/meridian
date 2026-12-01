import { notFound } from "next/navigation"
import { signInAgain } from "@/lib/api/action"

// The parts of an openapi-fetch result a page reads.
export type Result<T> = { data?: T; error?: unknown; response: Response }

// pageData returns what an API call for a page answered. A 401 sends the
// person to sign in, to come back to path; a 404 shows the not-found page;
// any other failure throws, which shows the error page. Pages that show data
// go through it: the proxy and the layouts only look for a cookie, and the
// API alone says who is asking.
export function pageData<T>(result: Result<T>, path: string): T {
  const { status } = result.response
  if (status === 401) signInAgain(path)
  if (status === 404) notFound()
  if (!result.response.ok || result.data === undefined) {
    throw new Error(`API call for ${path} failed: status ${status}`)
  }
  return result.data
}

// idParam reads a route's [id]: a page whose ID is not all digits is not
// found, without asking the API.
export function idParam(raw: string): number {
  const id = /^\d+$/.test(raw) ? Number(raw) : NaN
  if (!Number.isSafeInteger(id)) notFound()
  return id
}
