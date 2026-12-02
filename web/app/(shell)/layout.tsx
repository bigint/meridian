import { cookies } from "next/headers"
import { redirect } from "next/navigation"
import { FlashMessages } from "@/components/flash"
import { Sidebar } from "@/components/sidebar"
import type { Theme } from "@/components/theme-switch"
import { Topbar } from "@/components/topbar"
import { currentSession } from "@/lib/api/server"
import { readFlash } from "@/lib/flash"
import { themeFrom } from "@/lib/theme"

// The shell around every signed-in page: the sidebar, the top bar and the
// page itself. The person, the collapsed sidebar and the theme are rendered
// from the session and the cookies, so a reload shows no flicker. The grid's
// columns are the shell exception in app.css. A page marked data-wide (the
// board, the map, logs) takes the whole width.
export default async function ShellLayout({
  children,
}: Readonly<{ children: React.ReactNode }>) {
  const session = await currentSession()
  if (!session) redirect("/session/new")

  const store = await cookies()
  const collapsed = store.get("sidebar")?.value === "collapsed"
  const theme: Theme = themeFrom(store.get("theme")?.value)
  const flash = await readFlash()

  return (
    <div
      className="lg:grid lg:min-h-svh"
      data-shell=""
      data-collapsed={collapsed ? "" : undefined}
    >
      <Sidebar collapsed={collapsed} />
      <div className="min-w-0">
        <Topbar user={session.user} version={session.version} theme={theme} />
        <main
          id="main"
          className="mx-auto flex w-full max-w-6xl min-w-0 flex-col gap-5 px-4 py-5 has-data-wide:mx-0 has-data-wide:max-w-none lg:px-6"
        >
          <FlashMessages key={flash?.id ?? "none"} flash={flash} />
          {children}
        </main>
      </div>
    </div>
  )
}
