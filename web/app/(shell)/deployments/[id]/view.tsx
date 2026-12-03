"use client";

import { useQuery } from "@tanstack/react-query";
import Link from "next/link";
import { AutoRefresh } from "@/components/auto-refresh";
import { cancellable, DeploymentStatus } from "@/components/deployment-status";
import {
  AlertBox,
  PageHeader,
  ShortSha,
  TimeAgo,
  TitledSection
} from "@/components/page";
import { Pending } from "@/components/pending";
import { Button } from "@/components/ui/button";
import { Facts } from "@/components/ui/facts";
import { useAction } from "@/lib/api/action";
import { useIdParam } from "@/lib/api/page";
import { queries } from "@/lib/api/queries";
import { cancelDeployment } from "../../services/changes";
import { BuildLog } from "./build-log";

// One deployment: what it runs, its status, and its build log, live while it
// builds.
export function DeploymentView() {
  const id = useIdParam();
  const read = useQuery(queries.buildLog(id));
  const serviceId = read.data?.deployment.service_id;
  const owner = useQuery({
    ...queries.service(serviceId ?? 0),
    enabled: serviceId !== undefined
  });
  const cancel = useAction({
    run: () => cancelDeployment(id),
    done: () => ({ notice: `Deployment ${id} cancelled.` }),
    alert: true
  });
  if (!read.data || !owner.data) return <Pending queries={[read, owner]} />;
  const build = read.data;
  const d = build.deployment;
  const service = owner.data;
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
          <Button
            type="button"
            variant="danger"
            size="small"
            disabled={cancel.isPending}
            onClick={() => cancel.mutate()}
          >
            Cancel
          </Button>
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
  );
}
