// Pages a sign-in must never return to: it would land on the form again.
const refused = new Set(["/session/new"])

// The origin a candidate is resolved against. Only its shape matters: a value
// that resolves to any other origin points off-site.
const base = "http://meridian.invalid"

// safeReturnTo returns value when it is a path on this site, else "/". It
// refuses scheme-relative ("//host") and backslash ("/\host") forms, which
// browsers read as another host, and control characters, which URL parsing
// strips silently.
export function safeReturnTo(value: string | null | undefined): string {
  if (!value || !value.startsWith("/") || value.startsWith("//")) return "/"
  if (/[\\\u0000-\u001f\u007f]/.test(value)) return "/"
  let url: URL
  try {
    url = new URL(value, base)
  } catch {
    return "/"
  }
  if (url.origin !== base || refused.has(url.pathname)) return "/"
  return url.pathname + url.search
}
