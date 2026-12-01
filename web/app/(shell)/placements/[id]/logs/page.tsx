import type { Metadata } from "next"
import Link from "next/link"
import { Icon } from "@/components/icon"
import { LogsViewer } from "@/components/logs-viewer"
import { Badge, PageHeader } from "@/components/page"
import { idParam, pageData } from "@/lib/api/page"
import { api } from "@/lib/api/server"

export const metadata: Metadata = { title: "Logs · Meridian" }

// One container's logs.
export default async function PlacementLogsPage({
  params,
}: {
  params: Promise<{ id: string }>
}) {
  const id = idParam((await params).id)
  const view = pageData(
    await (
      await api()
    ).GET("/api/placements/{id}/logs", { params: { path: { id } } }),
    `/placements/${id}/logs`,
  )
  const p = view.placement!
  return (
    <div className="page--wide stack-l">
      <PageHeader
        title="Logs"
        meta={
          <>
            <span className="mono txt-small">{p.name}</span> on{" "}
            <Link href={`/servers/${p.server.id}`} className="link">
              {p.server.name}
            </Link>
            {!p.running && (
              <>
                {" "}
                <Badge>{p.state || "unknown"}</Badge>
              </>
            )}
          </>
        }
      >
        <Link href={`/servers/${p.server.id}`} className="btn btn--small">
          <Icon name="servers" />
          Server
        </Link>
        {p.app && (
          <Link
            href={`/apps/${p.app.id}/logs`}
            prefetch={false}
            className="btn btn--small"
          >
            <Icon name="logs" />
            All of {p.app.name}
          </Link>
        )}
      </PageHeader>
      <LogsViewer view={view} />
    </div>
  )
}
