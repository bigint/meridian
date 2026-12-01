import "server-only"
import createClient, { type Client } from "openapi-fetch"
import { cookies, headers } from "next/headers"
import type { components, paths } from "./schema"

export type User = components["schemas"]["User"]

// The cookie the API signs a session in with.
const sessionCookie = "session_id"

// The header that tells the API this call comes from the Next.js server.
const internalHeader = "X-Meridian-Internal"

// api returns a client for the Go API that speaks for the current request:
// it forwards the browser's cookies, so the API knows who is asking, and its
// X-Forwarded-For, so the sign-in rate limit counts the browser's address
// rather than ours.
export async function api(): Promise<Client<paths>> {
  const incoming = await headers()
  const outgoing: Record<string, string> = {}
  const token = process.env.MERIDIAN_INTERNAL_TOKEN
  if (token) outgoing[internalHeader] = token
  for (const name of ["cookie", "x-forwarded-for"]) {
    const value = incoming.get(name)
    if (value !== null) outgoing[name] = value
  }
  return createClient<paths>({
    baseUrl: process.env.MERIDIAN_API_URL || "http://127.0.0.1:3000",
    headers: outgoing,
    cache: "no-store",
  })
}

// currentUser returns the signed-in user, or null when there is none.
export async function currentUser(): Promise<User | null> {
  const { data, response } = await (await api()).GET("/api/session")
  if (response.status === 401) return null
  if (!data) throw new Error(`GET /api/session: status ${response.status}`)
  return data.user
}

// relaySessionCookie passes the session cookie an API response set on to the
// browser, or deletes it in the browser when the API cleared it. Call it from
// a Server Action or Route Handler, where cookies can be written.
export async function relaySessionCookie(res: Response): Promise<void> {
  const store = await cookies()
  for (const header of res.headers.getSetCookie()) {
    const cookie = parseSetCookie(header)
    if (cookie?.name !== sessionCookie) continue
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
}

type SetCookie = {
  name: string
  value: string
  secure: boolean
  expires?: Date
  maxAge?: number
  expired: boolean
}

// parseSetCookie reads the parts of a Set-Cookie header the relay keeps.
function parseSetCookie(header: string): SetCookie | null {
  const [pair = "", ...attributes] = header.split(";")
  const eq = pair.indexOf("=")
  if (eq < 1) return null
  const cookie: SetCookie = {
    name: pair.slice(0, eq).trim(),
    value: pair.slice(eq + 1).trim(),
    secure: false,
    expired: false,
  }
  for (const attribute of attributes) {
    const [key = "", ...rest] = attribute.split("=")
    const value = rest.join("=").trim()
    switch (key.trim().toLowerCase()) {
      case "secure":
        cookie.secure = true
        break
      case "expires": {
        const date = new Date(value)
        if (!Number.isNaN(date.getTime())) cookie.expires = date
        break
      }
      case "max-age": {
        const seconds = Number.parseInt(value, 10)
        if (!Number.isNaN(seconds)) cookie.maxAge = seconds
        break
      }
    }
  }
  cookie.expired =
    (cookie.maxAge !== undefined && cookie.maxAge <= 0) ||
    (cookie.maxAge === undefined &&
      cookie.expires !== undefined &&
      cookie.expires.getTime() <= Date.now())
  return cookie
}
