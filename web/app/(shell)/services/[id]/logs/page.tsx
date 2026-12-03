import type { Metadata } from "next"
import { LogsViewer } from "@/components/logs-viewer"
import { EmptyState } from "@/components/page"
import { idParam, pageData } from "@/lib/api/page"
import { api } from "@/lib/api/server"
import { ServiceHeader } from "../service-header"

export const metadata: Metadata = { title: "Logs · Meridian" }

// The Logs tab: the service's container, live.
export default async function ServiceLogsPage({
  params,
}: {
  params: Promise<{ id: string }>
}) {
  const id = idParam((await params).id)
  const path = `/services/${id}/logs`
  const client = await api()
  const [service, list, logs] = await Promise.all([
    client.GET("/api/services/{id}", { params: { path: { id } } }),
    client.GET("/api/services/{id}/deployments", { params: { path: { id } } }),
    client.GET("/api/services/{id}/logs", { params: { path: { id } } }),
  ])
  const detail = pageData(service, path)
  const { deployments } = pageData(list, path)
  const view = pageData(logs, path)
  return (
    // A fragment: the viewer fills the page only as a child of main.
    <>
      <ServiceHeader service={detail} deployments={deployments} tab="logs" />
      {view.sources.length > 0 ? (
        <LogsViewer view={view} />
      ) : (
        <EmptyState
          title={`No container reported for ${detail.name}`}
          icon="logs"
        >
          Logs appear here once its node reports the running container.
        </EmptyState>
      )}
    </>
  )
}
