import { redirect } from "next/navigation"
import { safeReturnTo } from "@/lib/return-to"

// The parts of an openapi-fetch result a page reads.
export type Result<T> = { data?: T; error?: unknown; response: Response }

// pageData returns what an API call for a page answered. A 401 sends the
// person to sign in, to come back to path; any other failure throws, which
// shows the error page. Pages that show data go through it: the proxy and
// the layouts only look for a cookie, and the API alone says who is asking.
export function pageData<T>(result: Result<T>, path: string): T {
  const { status } = result.response
  if (status === 401) {
    redirect(`/session/new?return_to=${encodeURIComponent(safeReturnTo(path))}`)
  }
  if (!result.response.ok || result.data === undefined) {
    throw new Error(`API call for ${path} failed: status ${status}`)
  }
  return result.data
}
