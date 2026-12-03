import type { Metadata } from "next"
import { PageHeader } from "@/components/page"
import { idParam, pageData } from "@/lib/api/page"
import { api } from "@/lib/api/server"

export const metadata: Metadata = { title: "Build log · Meridian" }

// One build's log, its last MiB.
export default async function BuildLogPage({
  params,
}: {
  params: Promise<{ id: string }>
}) {
  const id = idParam((await params).id)
  const log = pageData(
    await (
      await api()
    ).GET("/api/builds/{id}/log", {
      params: { path: { id } },
      parseAs: "text",
    }),
    `/builds/${id}/log`,
  )
  return (
    <>
      <PageHeader title="Build log" meta={<span>Build {id}</span>} />
      {log ? (
        <pre className="overflow-x-auto rounded-md border border-line bg-surface px-3 py-2 font-mono text-xs wrap-anywhere whitespace-pre-wrap">
          {log}
        </pre>
      ) : (
        <p className="text-ink-muted">Nothing logged yet.</p>
      )}
    </>
  )
}
