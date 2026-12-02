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
// from the session and the cookies, so a reload shows no flicker.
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
      className="shell"
      data-shell=""
      data-collapsed={collapsed ? "" : undefined}
    >
      <Sidebar collapsed={collapsed} />
      <div className="min-w-0">
        <Topbar user={session.user} version={session.version} theme={theme} />
        <main id="main" className="main main--narrow">
          <FlashMessages key={flash?.id ?? "none"} flash={flash} />
          {children}
        </main>
      </div>
    </div>
  )
}
