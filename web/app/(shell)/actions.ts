"use server"

import { cookies } from "next/headers"
import { redirect } from "next/navigation"
import { api } from "@/lib/api/server"
import { sessionCookie } from "@/lib/api/set-cookie"

// signOut ends the session and sends the person to the sign-in page. It does
// so even when the API can't be reached: the cookie goes either way.
export async function signOut(): Promise<void> {
  try {
    await (await api()).DELETE("/api/session")
  } catch {
    // Only the browser's cookie goes: the session itself stays valid on the
    // API's side until it idles out.
  }
  ;(await cookies()).delete(sessionCookie)
  redirect("/session/new")
}
