import { useQuery } from "@tanstack/react-query";
import { ConfirmButton } from "@/components/confirm-button";
import { Icon } from "@/components/icon";
import type { Deployment } from "@/components/service/deployment";
import { Alert } from "@/components/ui/alert";
import { Button } from "@/components/ui/button";
import { useAction } from "@/lib/api/action";
import { queries } from "@/lib/api/queries";
import type { components } from "@/lib/api/schema";
import { staged } from "@/lib/staged";
import { pluralize, toSentence } from "@/lib/text";
import { longDate } from "@/lib/time";
import { shortId } from "@/lib/uuid";
import { applyChanges, discardDraft, resumeAutoDeploy } from "../changes";

type Service = components["schemas"]["ServiceDetail"];

// What waits to deploy: the staged settings and nodes and changed
// variables, with Deploy and Discard. Deploying a move of a service with a
// volume asks first: its data stays behind. And, after a rollback, that
// pushes don't deploy.
export const PendingBanner = ({
  service,
  deployments
}: {
  service: Service;
  deployments: Deployment[];
}) => {
  const nodeIds = service.draft_node_ids;
  const names = [
    ...staged(service.settings, service.draft),
    ...(nodeIds ? ["nodes"] : [])
  ];
  const what = service.variables_changed ? [...names, "variables"] : names;
  const hasDraft = Boolean(service.draft || nodeIds);
  // A service whose volume holds data, staged off every node it runs on.
  const from = service.nodes[0];
  const moves =
    Boolean(service.settings.volume_path) &&
    from !== undefined &&
    nodeIds !== null &&
    !service.nodes.some((n) => nodeIds.includes(n.id));
  const servers = useQuery({ ...queries.servers(), enabled: moves });
  const to =
    servers.data?.servers.find((s) => s.id === nodeIds?.[0])?.name ??
    "the new node";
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
        <Alert
          tone="info"
          actions={
            <>
              {hasDraft && (
                <ConfirmButton
                  message={
                    names.length > 0
                      ? `Discard ${pluralize(names.length, "staged change")}?`
                      : "Discard the staged settings?"
                  }
                  detail="This can't be undone."
                  confirmLabel="Discard changes"
                  cancelLabel="Keep changes"
                  variant="plain-danger"
                  size="small"
                  disabled={discard.isPending}
                  onConfirm={() => discard.mutate()}
                >
                  Discard
                </ConfirmButton>
              )}
              {moves && from ? (
                <ConfirmButton
                  message={`Move ${service.name} to ${to}?`}
                  detail={`Its data on ${from.name} doesn't move with it: it starts with an empty volume on ${to}. ${from.name} keeps serving until ${to} is healthy.`}
                  confirmLabel="Move and deploy"
                  cancelLabel="Keep it here"
                  typeToConfirm={service.name}
                  size="small"
                  disabled={apply.isPending || apply.isSuccess}
                  onConfirm={() => apply.mutate()}
                >
                  <Icon name="deploying" />
                  Deploy changes
                </ConfirmButton>
              ) : (
                <Button
                  type="button"
                  size="small"
                  disabled={apply.isPending || apply.isSuccess}
                  onClick={() => apply.mutate()}
                >
                  <Icon name="deploying" />
                  Deploy changes
                </Button>
              )}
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
            {hasDraft &&
              (active
                ? ` Discard puts the settings back as #${shortId(active.id)} has them.`
                : " Discard puts the settings back.")}
          </span>
        </Alert>
      )}
      {service.auto_deploy_paused &&
        service.settings.source.kind === "repo" && (
          <Alert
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
          </Alert>
        )}
    </>
  );
};
