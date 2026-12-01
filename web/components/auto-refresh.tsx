"use client"

import { useRouter } from "next/navigation"
import { useEffect } from "react"
import { openLive } from "@/lib/live"

// The least time between two refreshes, and the fallback that catches what
// no event announces, such as an agent going silent.
const GAP = 3_000
const FALLBACK = 30_000

// Refreshes the page's server data when the hub says something changed (a
// snapshot, a sync, a deploy's run), as Rails' Turbo morph refreshes did.
// Client state and what is typed in forms stay. A hidden tab waits until it
// is shown again.
export function AutoRefresh() {
  const router = useRouter()
  useEffect(() => {
    let last = Date.now()
    let pending = false
    let timer: ReturnType<typeof setTimeout> | null = null

    const refresh = () => {
      if (document.hidden) {
        pending = true
        return
      }
      const wait = last + GAP - Date.now()
      if (wait > 0) {
        timer ??= setTimeout(() => {
          timer = null
          refresh()
        }, wait)
        return
      }
      pending = false
      last = Date.now()
      router.refresh()
    }
    const shown = () => {
      if (!document.hidden && pending) refresh()
    }

    const live = openLive({ stream: "refresh" }, { received: refresh })
    const fallback = setInterval(() => {
      if (Date.now() - last >= FALLBACK) refresh()
    }, FALLBACK)
    document.addEventListener("visibilitychange", shown)
    return () => {
      live.close()
      clearInterval(fallback)
      if (timer) clearTimeout(timer)
      document.removeEventListener("visibilitychange", shown)
    }
  }, [router])
  return null
}
