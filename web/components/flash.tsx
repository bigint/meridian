"use client"

import { usePathname } from "next/navigation"
import { useEffect, useState } from "react"
import { AlertBox } from "@/components/page"
import { flashCookie, type Flash } from "@/lib/flash-cookie"

// FlashMessages shows the notice a redirect left. The text is rendered as
// text, never as HTML.
//
// The cookie that carried it is cleared here when the component mounts,
// because with JavaScript the redirect's page is rendered inside the action's
// own response, which drops that render's Set-Cookie. Without JavaScript the
// proxy clears it. The shell layout is not rendered again on a client-side
// navigation, so the notice also goes once the person is on another page,
// and does not come back when they return.
export function FlashMessages({ flash }: { flash: Flash | null }) {
  const pathname = usePathname()
  const [shownOn] = useState(pathname)
  const [gone, setGone] = useState(false)
  if (!gone && pathname !== shownOn) setGone(true)

  useEffect(() => {
    if (flash) document.cookie = `${flashCookie}=; Max-Age=0; Path=/`
  }, [flash])

  if (!flash || gone) return null
  return (
    <>
      {flash.notice && <AlertBox>{flash.notice}</AlertBox>}
      {flash.alert && <AlertBox tone="bad">{flash.alert}</AlertBox>}
    </>
  )
}
