"use client";

import Link from "next/link";
import { ConfirmButton } from "@/components/confirm-button";
import { cancellable, DeploymentStatus } from "@/components/deployment-status";
import {
  Section,
  SectionHeader,
  SectionTitle,
  ShortSha,
  TimeAgo
} from "@/components/page";
import { Button } from "@/components/ui/button";
import { EmptyRow, Table, TableWrap } from "@/components/ui/table";
import { useAction } from "@/lib/api/action";
import type { components } from "@/lib/api/schema";
import { truncate } from "@/lib/text";
import { cancelDeployment, redeploy, rollback } from "../changes";

type Service = components["schemas"]["ServiceDetail"];
type Deployment = components["schemas"]["Deployment"];

const kinds: Record<Deployment["kind"], string> = {
  push: "Push",
  manual: "Deploy",
  rollback: "Rollback",
  redeploy: "Redeploy"
};

// What a deployment ran: its commit, or for an image service its image.
function What({ deployment }: { deployment: Deployment }) {
  if (deployment.commit_sha) {
    return (
      <>
        <ShortSha sha={deployment.commit_sha} />{" "}
        <span>{truncate(deployment.commit_message, 72)}</span>
      </>
    );
  }
  if (deployment.image) {
    return <code className="text-xs">{truncate(deployment.image, 72)}</code>;
  }
  return <span className="text-ink-faint">–</span>;
}

// The Deployments tab: the last 50, newest first, with Rollback and Cancel,
// and Redeploy for the service as it is set.
export function Deployments({
  service,
  deployments
}: {
  service: Service;
  deployments: Deployment[];
}) {
  const again = useAction({
    run: () => redeploy(service.id),
    done: (deployment) => ({ to: `/deployments/${deployment.id}` }),
    alert: true
  });
  const back = useAction({
    run: (id: number) => rollback(id),
    done: (deployment) => ({ to: `/deployments/${deployment.id}` }),
    alert: true
  });
  const cancel = useAction({
    run: (id: number) => cancelDeployment(id),
    done: (_, id) => ({ notice: `Deployment ${id} cancelled.` }),
    alert: true
  });
  return (
    <Section aria-labelledby="section-deployments">
      <SectionHeader>
        <SectionTitle id="section-deployments" count={deployments.length}>
          Deployments
        </SectionTitle>
        <Button
          type="button"
          size="small"
          disabled={again.isPending || again.isSuccess}
          onClick={() => again.mutate()}
        >
          Redeploy
        </Button>
      </SectionHeader>
      <TableWrap>
        <Table>
          <thead>
            <tr>
              <th scope="col">Deployment</th>
              <th scope="col">Status</th>
              <th scope="col">What</th>
              <th scope="col">By</th>
              <th scope="col">When</th>
              <th scope="col" className="text-end">
                <span className="sr-only">Actions</span>
              </th>
            </tr>
          </thead>
          <tbody>
            {deployments.map((d) => (
              <tr key={d.id}>
                <th scope="row" className="whitespace-nowrap">
                  <Link href={`/deployments/${d.id}`}>
                    {kinds[d.kind]} {d.id}
                  </Link>
                </th>
                <td className="whitespace-nowrap">
                  <DeploymentStatus status={d.status} />
                </td>
                <td className="max-w-md truncate">
                  <What deployment={d} />
                </td>
                <td className="whitespace-nowrap">{d.actor ?? "Meridian"}</td>
                <td className="whitespace-nowrap">
                  <TimeAgo time={d.created_at} />
                </td>
                <td className="text-end whitespace-nowrap">
                  {cancellable(d.status) && (
                    <Button
                      type="button"
                      variant="plain-danger"
                      size="small"
                      disabled={cancel.isPending}
                      onClick={() => cancel.mutate(d.id)}
                    >
                      Cancel
                    </Button>
                  )}
                  {d.image &&
                    d.status !== "active" &&
                    !cancellable(d.status) && (
                      <ConfirmButton
                        message={`Roll ${service.name} back to deployment ${d.id}? Its image, settings and variables come back, and auto-deploy turns off so the next push can't undo it.`}
                        variant="plain"
                        size="small"
                        disabled={back.isPending || back.isSuccess}
                        onConfirm={() => back.mutate(d.id)}
                      >
                        Rollback
                      </ConfirmButton>
                    )}
                </td>
              </tr>
            ))}
            {deployments.length === 0 && (
              <EmptyRow columns={6}>No deployments yet.</EmptyRow>
            )}
          </tbody>
        </Table>
      </TableWrap>
    </Section>
  );
}
