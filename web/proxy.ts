import { NextResponse, type NextRequest } from "next/server"
import { flashCookie } from "@/lib/flash-cookie"
import { sessionCookie } from "@/lib/api/set-cookie"
import { contentSecurityPolicy } from "@/lib/csp"

// Paths a visitor with no session may open, and the invite links under
// /invite/.
const open = new Set(["/session/new", "/first_run", "/healthz"])
const isOpen = (path: string) => open.has(path) || path.startsWith("/invite/")

// proxy gives every page request a fresh nonce and the policy that allows
// it, and sends a GET with no session cookie to the sign-in page. It only
// looks for the cookie; pages ask the API whether the session is real.
export function proxy(request: NextRequest) {
  const { pathname, search } = request.nextUrl

  if (
    request.method === "GET" &&
    !isOpen(pathname) &&
    !request.cookies.has(sessionCookie)
  ) {
    // web/AGENTS.md forbids building an absolute URL from request.url, which
    // behind the Go proxy is 127.0.0.1:3001. Here it is safe: Next.js sends a
    // redirect made in the proxy file as a path relative to the request, so
    // the browser never sees that host.
    const returnTo = encodeURIComponent(pathname + search)
    return NextResponse.redirect(
      new URL(`/session/new?return_to=${returnTo}`, request.url),
    )
  }

  const nonce = Buffer.from(crypto.randomUUID()).toString("base64")
  const policy = contentSecurityPolicy(
    nonce,
    process.env.NODE_ENV === "development",
  )

  // Next.js reads the nonce from the request's policy and puts it on the
  // scripts it renders; x-nonce is for our own components.
  const requestHeaders = new Headers(request.headers)
  requestHeaders.set("x-nonce", nonce)
  requestHeaders.set("Content-Security-Policy", policy)

  const response = NextResponse.next({ request: { headers: requestHeaders } })
  response.headers.set("Content-Security-Policy", policy)

  // A notice is shown by the page this GET opens, so it is spent. (With
  // JavaScript the page it was left for clears it itself: see FlashMessages.)
  // The header is written by hand: response.cookies would also delete the
  // cookie from the request the page renders with, and the page needs it.
  if (request.method === "GET" && request.cookies.has(flashCookie)) {
    response.headers.append(
      "Set-Cookie",
      `${flashCookie}=; Max-Age=0; Path=/; SameSite=Lax`,
    )
  }
  return response
}

export const config = {
  matcher: [
    // Everything but Next.js' own assets and the files in public/. Router
    // prefetches skip it too: they render no document to protect.
    {
      source: "/((?!_next/static|_next/image|favicon.ico|icon.svg).*)",
      missing: [
        { type: "header", key: "next-router-prefetch" },
        { type: "header", key: "purpose", value: "prefetch" },
      ],
    },
  ],
}
