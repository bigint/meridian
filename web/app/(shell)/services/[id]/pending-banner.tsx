"use client";

import { AlertBox } from "@/components/page";
import { Button } from "@/components/ui/button";
import { useAction } from "@/lib/api/action";
import type { components } from "@/lib/api/schema";
import { staged } from "@/lib/staged";
import { pluralize, toSentence } from "@/lib/text";
import { longDate } from "@/lib/time";
import { applyChanges, discardDraft, resumeAutoDeploy } from "../changes";

type Service = components["schemas"]["ServiceDetail"];
type Deployment = components["schemas"]["Deployment"];

// What waits to deploy: the staged settings and changed variables, with
// Deploy and Discard. And, after a rollback, that pushes don't deploy.
export function PendingBanner({
  service,
  deployments
}: {
  service: Service;
  deployments: Deployment[];
}) {
  const names = staged(service.settings, service.draft);
  const variables = service.pending_changes > names.length;
  const what = variables ? [...names, "variables"] : names;
  const rollback = deployments.find((d) => d.kind === "rollback");
  const apply = useAction({
    run: () => applyChanges(service.id),
    done: (deployment) => ({ to: `/deployments/${deployment.id}` }),
    alert: true
  });
  const discard = useAction({
    run: () => discardDraft(service.id),
    done: () => ({ notice: "Discarded the staged settings." }),
    alert: true
  });
  const resume = useAction({
    run: () => resumeAutoDeploy(service.id),
    done: () => ({ notice: "Auto-deploy is on. The next push deploys." }),
    alert: true
  });
  return (
    <>
      {service.pending_changes > 0 && (
        <AlertBox
          tone="warn"
          title={pluralize(service.pending_changes, "change")}
        >
          <p>
            Staged: {toSentence(what)}. Nothing changes until you deploy them.
          </p>
          <div className="mt-1 flex gap-2">
            <Button
              type="button"
              variant="primary"
              size="small"
              disabled={apply.isPending || apply.isSuccess}
              onClick={() => apply.mutate()}
            >
              Deploy
            </Button>
            {service.draft && (
              <Button
                type="button"
                size="small"
                disabled={discard.isPending}
                onClick={() => discard.mutate()}
              >
                Discard
              </Button>
            )}
          </div>
        </AlertBox>
      )}
      {service.auto_deploy_paused && (
        <AlertBox>
          <p>
            {rollback
              ? `Auto-deploy is off since the rollback on ${longDate(new Date(rollback.created_at))}.`
              : "Auto-deploy is off since a rollback."}{" "}
            Pushes to the branch don&apos;t deploy until you turn it back on.
          </p>
          <div>
            <Button
              type="button"
              size="small"
              disabled={resume.isPending}
              onClick={() => resume.mutate()}
            >
              Turn back on
            </Button>
          </div>
        </AlertBox>
      )}
    </>
  );
}
