import { truncate } from "@/lib/text"

// The cookie that carries a notice across a redirect. It holds a sentence the
// page is about to show and nothing else, and the page clears it, so it is
// neither HttpOnly nor signed.
export const flashCookie = "flash"

// The longest a notice or an alert is kept, in characters.
export const flashLength = 500

export type Flash = { id: string; notice?: string; alert?: string }

// parseFlash reads the cookie's value, or returns null unless it is JSON of
// the Flash shape with a notice or an alert. The cookie is not signed, so
// nothing else in it is kept, and each message is cut as setFlash cuts it.
export function parseFlash(value: string | undefined): Flash | null {
  if (!value) return null
  let parsed: unknown
  try {
    parsed = JSON.parse(value)
  } catch {
    return null
  }
  if (typeof parsed !== "object" || parsed === null || Array.isArray(parsed)) {
    return null
  }
  const { id, notice, alert } = parsed as Record<string, unknown>
  if (typeof id !== "string" || id === "") return null
  if (notice !== undefined && typeof notice !== "string") return null
  if (alert !== undefined && typeof alert !== "string") return null
  if (notice === undefined && alert === undefined) return null
  const flash: Flash = { id }
  if (notice !== undefined) flash.notice = truncate(notice, flashLength)
  if (alert !== undefined) flash.alert = truncate(alert, flashLength)
  return flash
}
