import "server-only"
import { cookies, headers } from "next/headers"
import {
  flashCookie,
  flashLength,
  parseFlash,
  type Flash,
} from "@/lib/flash-cookie"
import { truncate } from "@/lib/text"

// setFlash leaves a notice or an alert for the next page the person sees.
// Call it in a Server Action before redirect(). The cookie lives a minute and
// holds only the sentences, as text.
export async function setFlash(message: {
  notice?: string
  alert?: string
}): Promise<void> {
  const flash: Flash = { id: crypto.randomUUID() }
  if (message.notice) flash.notice = truncate(message.notice, flashLength)
  if (message.alert) flash.alert = truncate(message.alert, flashLength)
  if (!flash.notice && !flash.alert) return

  const secure = (await headers()).get("x-forwarded-proto") === "https"
  ;(await cookies()).set({
    name: flashCookie,
    value: JSON.stringify(flash),
    path: "/",
    sameSite: "lax",
    maxAge: 60,
    secure,
    // Not HttpOnly: the page clears it once it has shown it.
    httpOnly: false,
  })
}

// readFlash returns the notice a redirect left, or null.
export async function readFlash(): Promise<Flash | null> {
  return parseFlash((await cookies()).get(flashCookie)?.value)
}
