import type { Metadata } from "next"
import { LogsViewer } from "@/components/logs-viewer"
import { EmptyState, PageHeader } from "@/components/page"
import { pageData } from "@/lib/api/page"
import { api } from "@/lib/api/server"
import { pluralize } from "@/lib/text"

export const metadata: Metadata = { title: "Traffic · Meridian" }

// Every app's requests at once, as kamal-proxy logs them across the fleet.
export default async function TrafficPage() {
  const view = pageData(await (await api()).GET("/api/traffic"), "/traffic")
  const n = view.sources.length
  const where =
    n < view.proxy_servers
      ? `the first ${n} of ${view.proxy_servers} servers`
      : pluralize(n, "server")
  return (
    <div className="page--wide stack-l">
      <PageHeader
        title="Traffic"
        meta={`Every app, through kamal-proxy on ${where}`}
      />
      {n > 0 ? (
        <LogsViewer
          view={view}
          streams={false}
          empty="No requests yet. Each one any app serves shows up here, with the server and container that answered."
        />
      ) : (
        <EmptyState title="No kamal-proxy reported" icon="traffic">
          Traffic appears here once an agent reports kamal-proxy on a server.
        </EmptyState>
      )}
    </div>
  )
}
