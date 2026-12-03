"use client";

import { Icon } from "@/components/icon";
import type { Deployment } from "@/components/service/deployment";
import { Button } from "@/components/ui/button";
import { useAction } from "@/lib/api/action";
import type { components } from "@/lib/api/schema";
import { staged } from "@/lib/staged";
import { pluralize, toSentence } from "@/lib/text";
import { longDate } from "@/lib/time";
import { applyChanges, discardDraft, resumeAutoDeploy } from "../changes";

type Service = components["schemas"]["ServiceDetail"];

// A banner across the page: an icon, what it says, and its buttons.
const Banner = ({
  tone,
  children,
  actions
}: {
  tone: "info" | "warn";
  children: React.ReactNode;
  actions: React.ReactNode;
}) => {
  return (
    <div
      className={
        tone === "info"
          ? "flex flex-wrap items-start gap-2.5 rounded-tile border border-info-line bg-info-soft px-3.5 py-3"
          : "flex flex-wrap items-start gap-2.5 rounded-tile border border-warn-line bg-warn-soft px-3.5 py-3"
      }
      role="status"
    >
      <Icon
        name={tone === "info" ? "info" : "warn"}
        className={tone === "info" ? "mt-0.5 text-info" : "mt-0.5 text-warn"}
      />
      <div className="flex min-w-0 flex-1 basis-72 flex-col gap-0.5">
        {children}
      </div>
      <div className="flex flex-wrap gap-2">{actions}</div>
    </div>
  );
};

// What waits to deploy: the staged settings and changed variables, with
// Deploy and Discard. And, after a rollback, that pushes don't deploy.
export const PendingBanner = ({
  service,
  deployments
}: {
  service: Service;
  deployments: Deployment[];
}) => {
  const names = staged(service.settings, service.draft);
  const variables = service.pending_changes > names.length;
  const what = variables ? [...names, "variables"] : names;
  const rollback = deployments.find((d) => d.kind === "rollback");
  const active = service.active;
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
        <Banner
          tone="info"
          actions={
            <>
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
              <Button
                type="button"
                size="small"
                disabled={apply.isPending || apply.isSuccess}
                onClick={() => apply.mutate()}
              >
                <Icon name="upload" />
                Deploy
              </Button>
            </>
          }
        >
          <span className="font-medium">
            {pluralize(service.pending_changes, "staged change")}:{" "}
            {toSentence(what)}
          </span>
          <span className="text-xs text-ink-muted">
            They are saved but not running. Nothing changes until you deploy
            them.
            {service.draft &&
              (active
                ? ` Discard puts the settings back as #${active.id} has them.`
                : " Discard puts the settings back.")}
          </span>
        </Banner>
      )}
      {service.auto_deploy_paused && (
        <Banner
          tone="warn"
          actions={
            <Button
              type="button"
              size="small"
              disabled={resume.isPending}
              onClick={() => resume.mutate()}
            >
              Turn back on
            </Button>
          }
        >
          <span className="font-medium">Auto-deploy is off</span>
          <span className="text-xs text-ink-muted">
            {rollback
              ? `Off since the rollback on ${longDate(new Date(rollback.created_at))}.`
              : "Off since a rollback."}{" "}
            Pushes to the branch don&apos;t deploy until you turn it back on.
          </span>
        </Banner>
      )}
    </>
  );
};
