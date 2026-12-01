import type { Metadata } from "next"
import Link from "next/link"
import { Icon } from "@/components/icon"
import { LogsViewer } from "@/components/logs-viewer"
import { EmptyState, PageHeader } from "@/components/page"
import { idParam, pageData } from "@/lib/api/page"
import { api } from "@/lib/api/server"
import { pluralize } from "@/lib/text"

export const metadata: Metadata = { title: "Traffic · Meridian" }

// An app's requests, as kamal-proxy logs them on every server it runs on.
export default async function AppTrafficPage({
  params,
}: {
  params: Promise<{ id: string }>
}) {
  const id = idParam((await params).id)
  const view = pageData(
    await (
      await api()
    ).GET("/api/apps/{id}/traffic", { params: { path: { id } } }),
    `/apps/${id}/traffic`,
  )
  const app = view.app!
  return (
    <div className="page--wide stack-l">
      <PageHeader
        title="Traffic"
        meta={
          <>
            <Link href={`/apps/${app.id}`} className="link">
              {app.name}
            </Link>{" "}
            through kamal-proxy on {pluralize(view.sources.length, "server")}
          </>
        }
      >
        <Link
          href={`/apps/${app.id}/logs`}
          prefetch={false}
          className="btn btn--small"
        >
          <Icon name="logs" />
          Logs
        </Link>
      </PageHeader>
      {view.sources.length > 0 ? (
        <LogsViewer
          view={view}
          streams={false}
          empty={`No requests yet. Each one ${app.name} serves shows up here, with the server and container that answered.`}
        />
      ) : (
        <EmptyState
          title={`No kamal-proxy reported for ${app.name}`}
          icon="traffic"
        >
          Traffic appears here once an agent reports kamal-proxy on a server
          this app runs on.
        </EmptyState>
      )}
    </div>
  )
}
