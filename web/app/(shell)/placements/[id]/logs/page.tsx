import type { Metadata } from "next"
import Link from "next/link"
import { Icon } from "@/components/icon"
import { LogsViewer } from "@/components/logs-viewer"
import { Badge, PageHeader } from "@/components/page"
import { idParam, pageData } from "@/lib/api/page"
import { api } from "@/lib/api/server"
import { ButtonLink } from "@/components/ui/button"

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
    <>
      <PageHeader
        title="Logs"
        meta={
          <>
            <span className="font-mono text-xs">{p.name}</span> on{" "}
            <Link
              href={`/servers/${p.server.id}`}
              className="text-accent hover:underline"
            >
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
        <ButtonLink href={`/servers/${p.server.id}`} size="small">
          <Icon name="servers" />
          Server
        </ButtonLink>
        {p.app && (
          <ButtonLink
            href={`/services/${p.app.id}/logs`}
            prefetch={false}
            size="small"
          >
            <Icon name="logs" />
            All of {p.app.name}
          </ButtonLink>
        )}
      </PageHeader>
      <LogsViewer view={view} />
    </>
  )
}
