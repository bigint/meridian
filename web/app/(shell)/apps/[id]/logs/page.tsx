import type { Metadata } from "next"
import Link from "next/link"
import { LogsViewer } from "@/components/logs-viewer"
import { EmptyState, PageHeader } from "@/components/page"
import { idParam, pageData } from "@/lib/api/page"
import { api } from "@/lib/api/server"
import { pluralize } from "@/lib/text"

export const metadata: Metadata = { title: "Logs · Meridian" }

// An app's logs, merged across every server it runs on.
export default async function AppLogsPage({
  params,
}: {
  params: Promise<{ id: string }>
}) {
  const id = idParam((await params).id)
  const view = pageData(
    await (
      await api()
    ).GET("/api/apps/{id}/logs", { params: { path: { id } } }),
    `/apps/${id}/logs`,
  )
  const app = view.app!
  return (
    <>
      <PageHeader
        title="Logs"
        meta={
          <>
            <Link
              href={`/apps/${app.id}`}
              className="text-accent hover:underline"
            >
              {app.name}
            </Link>{" "}
            on {pluralize(view.servers_count, "server")}
          </>
        }
      />
      {view.sources.length > 0 ? (
        <LogsViewer view={view} />
      ) : (
        <EmptyState
          title={`No containers reported for ${app.name}`}
          icon="logs"
        >
          Logs appear here once an agent reports its containers.
        </EmptyState>
      )}
    </>
  )
}
