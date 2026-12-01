"use server"

import { cookies } from "next/headers"
import { redirect } from "next/navigation"
import { api } from "@/lib/api/server"

// signOut ends the session and sends the person to the sign-in page. It does
// so even when the API can't be reached: the cookie goes either way.
export async function signOut(): Promise<void> {
  try {
    await (await api()).DELETE("/api/session")
  } catch {
    // The session ends on the API's side when it is next reachable and the
    // cookie is gone from this browser.
  }
  ;(await cookies()).delete("session_id")
  redirect("/session/new")
}
