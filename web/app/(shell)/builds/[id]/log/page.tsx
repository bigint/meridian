import type { Metadata } from "next"
import { Icon } from "@/components/icon"
import { PageHeader } from "@/components/page"
import { ButtonLink } from "@/components/ui/button"
import { idParam, pageData } from "@/lib/api/page"
import { api } from "@/lib/api/server"

export const metadata: Metadata = { title: "Build log · Meridian" }

// One build's log, its last MiB.
export default async function BuildLogPage({
  params,
  searchParams,
}: {
  params: Promise<{ id: string }>
  searchParams: Promise<{ app?: string | string[] }>
}) {
  const id = idParam((await params).id)
  // The app whose Builds table linked here, for the way back.
  const app = (await searchParams).app
  const appId = typeof app === "string" && /^\d+$/.test(app) ? app : null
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
      <PageHeader title="Build log" meta={<span>Build {id}</span>}>
        {appId && (
          <ButtonLink href={`/apps/${appId}`} size="small">
            <Icon name="apps" />
            Back to the app
          </ButtonLink>
        )}
      </PageHeader>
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
