import type { Metadata } from "next"
import Link from "next/link"
import { AutoRefresh } from "@/components/auto-refresh"
import { DeploymentStatus, cancellable } from "@/components/deployment-status"
import {
  AlertBox,
  PageHeader,
  ShortSha,
  TimeAgo,
  TitledSection,
} from "@/components/page"
import { idParam, pageData } from "@/lib/api/page"
import { api } from "@/lib/api/server"
import { Button } from "@/components/ui/button"
import { Facts } from "@/components/ui/facts"
import { cancelDeployment } from "../../services/actions"
import { BuildLog } from "./build-log"

export const metadata: Metadata = { title: "Deployment · Meridian" }

// One deployment: what it runs, its status, and its build log, live while it
// builds.
export default async function DeploymentPage({
  params,
}: {
  params: Promise<{ id: string }>
}) {
  const id = idParam((await params).id)
  const path = `/deployments/${id}`
  const client = await api()
  const build = pageData(
    await client.GET("/api/deployments/{id}/build-log", {
      params: { path: { id } },
    }),
    path,
  )
  const d = build.deployment
  const service = pageData(
    await client.GET("/api/services/{id}", {
      params: { path: { id: d.service_id } },
    }),
    path,
  )
  return (
    <div className="flex flex-col gap-5">
      <AutoRefresh />
      <PageHeader
        title={`Deployment ${d.id}`}
        meta={
          <>
            of{" "}
            <Link
              href={`/services/${service.id}`}
              className="text-accent hover:underline"
            >
              {service.name}
            </Link>{" "}
            <DeploymentStatus status={d.status} />
          </>
        }
      >
        {cancellable(d.status) && (
          <form action={cancelDeployment.bind(null, d.id, null)}>
            <Button type="submit" variant="danger" size="small">
              Cancel
            </Button>
          </form>
        )}
      </PageHeader>
      {d.error && (
        <AlertBox tone="bad" title="It failed">
          <p className="wrap-anywhere">{d.error}</p>
        </AlertBox>
      )}
      <Facts>
        {d.commit_sha && (
          <>
            <dt>Commit</dt>
            <dd>
              <ShortSha sha={d.commit_sha} /> {d.commit_message}
            </dd>
          </>
        )}
        {d.image && (
          <>
            <dt>Image</dt>
            <dd className="font-mono text-xs">{d.image}</dd>
          </>
        )}
        <dt>By</dt>
        <dd>{d.actor ?? "Meridian"}</dd>
        <dt>Made</dt>
        <dd>
          <TimeAgo time={d.created_at} />
        </dd>
        {d.finished_at && (
          <>
            <dt>Finished</dt>
            <dd>
              <TimeAgo time={d.finished_at} />
            </dd>
          </>
        )}
      </Facts>
      <TitledSection title="Build log">
        <BuildLog
          deploymentId={d.id}
          log={build.log}
          building={cancellable(d.status)}
        />
      </TitledSection>
    </div>
  )
}
