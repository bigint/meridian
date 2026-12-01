import "server-only"
import createClient, { type Client } from "openapi-fetch"
import { cookies, headers } from "next/headers"
import { cache } from "react"
import type { components, paths } from "./schema"
import { sessionCookie, sessionCookieFrom } from "./set-cookie"

export type User = components["schemas"]["User"]

// The header that tells the API this call comes from the Next.js server.
const internalHeader = "X-Meridian-Internal"

// api returns a client for the Go API that speaks for the current request:
// it forwards the browser's cookies, so the API knows who is asking; its
// X-Forwarded-For, so the sign-in rate limit counts the browser's address
// rather than ours; and its X-Request-Id, which the Go server gave the page's
// request, so the API's log lines carry the same ID. It never follows a
// redirect, which would carry the internal token to wherever the redirect
// points.
export async function api(): Promise<Client<paths>> {
  const incoming = await headers()
  const outgoing: Record<string, string> = {}
  const token = process.env.MERIDIAN_INTERNAL_TOKEN
  if (token) outgoing[internalHeader] = token
  for (const name of ["cookie", "x-forwarded-for", "x-request-id"]) {
    const value = incoming.get(name)
    if (value !== null) outgoing[name] = value
  }
  return createClient<paths>({
    baseUrl: process.env.MERIDIAN_API_URL || "http://127.0.0.1:3000",
    headers: outgoing,
    cache: "no-store",
    redirect: "error",
  })
}

export type Session = { user: User; version: string }

// currentSession returns the signed-in user and the server's version, or null
// when there is no session. Any other failure throws. It asks the API once
// per request, however many layouts and pages call it.
export const currentSession = cache(async (): Promise<Session | null> => {
  const { data, response } = await (await api()).GET("/api/session")
  if (response.status === 401) return null
  if (!data) throw new Error(`GET /api/session: status ${response.status}`)
  return data
})

// currentUser returns the signed-in user, or null when there is none.
export async function currentUser(): Promise<User | null> {
  return (await currentSession())?.user ?? null
}

// relaySessionCookie passes the session cookie an API response set on to the
// browser, or deletes it in the browser when the API cleared it. Call it from
// a Server Action or Route Handler, where cookies can be written.
export async function relaySessionCookie(res: Response): Promise<void> {
  const cookie = sessionCookieFrom(res.headers.getSetCookie())
  if (!cookie) return
  const store = await cookies()
  const options = {
    name: sessionCookie,
    path: "/",
    httpOnly: true,
    sameSite: "lax" as const,
    secure: cookie.secure,
  }
  if (cookie.expired) {
    store.delete(options)
  } else {
    store.set({
      ...options,
      value: cookie.value,
      expires: cookie.expires,
      maxAge: cookie.maxAge,
    })
  }
}
