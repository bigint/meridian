import { ActorAvatar } from "@/components/avatar";
import { Legend, StackBar } from "@/components/charts/stack-bar";
import { ConfirmButton } from "@/components/confirm-button";
import { PinnedImage, shortImage } from "@/components/deployment/image";
import { DeploymentStatus } from "@/components/deployment-status";
import { Icon } from "@/components/icon";
import { Link } from "@/components/link";
import { Badge, TimeAgo } from "@/components/page";
import { buttonClass } from "@/components/ui/button";
import { Card, CardHeader } from "@/components/ui/card";
import { Facts } from "@/components/ui/facts";
import { dotClass } from "@/components/ui/status";
import type { ServiceDetail } from "@/lib/api/types";
import { can, useRole } from "@/lib/role";
import { staged } from "@/lib/staged";
import { pluralize, toSentence } from "@/lib/text";
import { clockUtc, timeAgoInWords } from "@/lib/time";
import { shortId } from "@/lib/uuid";
import { type Deployment, duration, kindWords, seconds } from "./deployment";
import { NodeLinks } from "./node-links";

type Service = ServiceDetail;

const rollbackLosses = (service: Service, to: string): string[] => {
  const lost: string[] = [];
  const names = staged(service.settings, service.draft);
  if (names.length > 0) {
    const are = names.length === 1 ? "is" : "are";
    lost.push(
      `The ${pluralize(names.length, "staged change")} (${toSentence(names)}) ${are} thrown away.`
    );
  }
  if (service.variables_changed) {
    lost.push(
      `The variables saved since the last deploy are lost: they go back to #${shortId(to)}'s.`
    );
  }
  return lost;
};

export const RollbackButton = ({
  service,
  to,
  onConfirm,
  disabled,
  small = false,
  children
}: {
  service: Service;
  to: string;
  onConfirm: () => void;
  disabled: boolean;
  small?: boolean;
  children: React.ReactNode;
}) => {
  const lost = rollbackLosses(service, to);
  const detail = [
    "Its image, settings and variables come back, and auto-deploy turns off so the next push can't undo it.",
    ...lost,
    ...(lost.length > 0 ? ["This can't be undone."] : [])
  ].join(" ");
  return (
    <ConfirmButton
      message={`Roll ${service.name} back to deployment ${to}?`}
      detail={detail}
      confirmLabel={`Roll back to #${shortId(to)}`}
      variant={lost.length > 0 ? "danger" : undefined}
      size={small ? "small" : undefined}
      disabled={disabled}
      onConfirm={onConfirm}
    >
      {children}
    </ConfirmButton>
  );
};

const Summary = ({
  active,
  branch
}: {
  active: Deployment;
  branch: string | null | undefined;
}) => (
  <div className="flex min-w-0 flex-1 basis-96 flex-col gap-2">
    <div className="flex flex-wrap items-center gap-2.5">
      <Link
        href={`/deployments/${active.id}`}
        className="text-lg/6 font-semibold"
      >
        #{shortId(active.id)}
      </Link>
      <Badge>{kindWords[active.kind]}</Badge>
      {active.commit_sha && <Badge mono>{active.commit_sha.slice(0, 7)}</Badge>}
    </div>
    <p className="text-base/6 font-semibold wrap-anywhere">
      {active.commit_message ||
        (active.image && shortImage(active.image)) ||
        "No commit"}
    </p>
    <div className="flex flex-wrap items-center gap-x-3.5 gap-y-1 text-xs text-ink-muted">
      <span className="inline-flex items-center gap-1.5">
        <ActorAvatar actor={active.actor} email={active.actor_email} />
        {active.actor ?? "Meridian"} via {kindWords[active.kind]}
      </span>
      {branch && (
        <span className="inline-flex items-center gap-1">
          <Icon name="repo" size={14} />
          <span className="font-mono">{branch}</span>
        </span>
      )}
      <span>
        made <TimeAgo time={active.created_at} />, {clockUtc(active.created_at)}
      </span>
    </div>
  </div>
);

const Phases = ({
  active,
  healthPath
}: {
  active: Deployment;
  healthPath: Service["settings"]["health_path"];
}) => {
  const queued = seconds(active.created_at, active.started_at);
  const rest = seconds(active.started_at, active.finished_at);
  const total = seconds(active.created_at, active.finished_at);
  if (total == null) return null;
  return (
    <div className="flex flex-col gap-2">
      <div className="flex flex-wrap justify-between gap-3 text-xs text-ink-muted">
        <span className="font-medium">From asked to live</span>
        <span>
          Total <b className="text-ink">{duration(total)}</b>
        </span>
      </div>
      {queued == null ? (
        <p className="text-xs text-ink-muted">
          Phases not recorded for this deploy.
        </p>
      ) : (
        <>
          <StackBar
            parts={[
              { label: "Queued", value: queued, tone: "line" },
              { label: "Build and start", value: rest ?? 0, tone: "1" }
            ]}
            label={`Queued ${duration(queued)}, build and start ${duration(rest)}; ${duration(total)} in all`}
          />
          <Legend
            items={[
              { label: `Queued ${duration(queued)}`, tone: "line" },
              {
                label: (
                  <>
                    Build and start {duration(rest)}
                    {healthPath && (
                      <>
                        {" "}
                        · healthy on{" "}
                        <span className="font-mono">GET {healthPath}</span>
                      </>
                    )}
                  </>
                ),
                tone: "1"
              }
            ]}
          />
        </>
      )}
    </div>
  );
};

export const ActiveDeployment = ({
  service,
  active,
  previous,
  onRollback,
  rollingBack
}: {
  service: Service;
  active: Deployment;
  previous: Deployment | null;
  onRollback: (id: string) => void;
  rollingBack: boolean;
}) => {
  const writes = can(useRole(), "member");
  const branch =
    service.settings.source.kind === "repo"
      ? service.settings.source.branch
      : null;
  return (
    <Card as="section" aria-labelledby="section-active">
      <CardHeader
        id="section-active"
        title={
          <>
            Active deployment <DeploymentStatus status="active" />
          </>
        }
      >
        {active.finished_at && (
          <span className="inline-flex items-center gap-2 text-xs font-normal text-ink-muted">
            <span className={dotClass("ok")} aria-hidden="true" />
            Live for {timeAgoInWords(new Date(active.finished_at), new Date())}
          </span>
        )}
      </CardHeader>
      <div className="flex flex-col gap-5 p-4">
        <div className="flex flex-wrap items-start gap-6">
          <Summary active={active} branch={branch} />
          <Facts className="min-w-0 flex-1 basis-80">
            {active.image && (
              <>
                <dt>Image</dt>
                <dd className="min-w-0">
                  <PinnedImage image={active.image} className="text-xs" />
                </dd>
              </>
            )}
            {service.nodes.length > 0 && (
              <>
                <dt>Running on</dt>
                <dd>
                  <NodeLinks
                    nodes={service.nodes}
                    className="text-accent underline decoration-ink-subtle underline-offset-2 hover:decoration-current"
                  />
                  {active.finished_at &&
                    ` since ${clockUtc(active.finished_at)}`}
                </dd>
              </>
            )}
            {active.error && (
              <>
                <dt>Note</dt>
                <dd>{active.error}</dd>
              </>
            )}
          </Facts>
        </div>
        <Phases active={active} healthPath={service.settings.health_path} />
      </div>
      <div className="flex flex-wrap items-center gap-2 border-t border-line px-4 py-2.5 text-xs text-ink-muted">
        <span className="flex-1">
          {writes &&
            (previous
              ? `Rolling back starts #${shortId(previous.id)}'s image again; nothing is rebuilt.`
              : "No earlier image to roll back to.")}
        </span>
        <Link
          href={`/deployments/${active.id}`}
          className={buttonClass("default", "small")}
        >
          <Icon name="logs" />
          View build log
        </Link>
        {writes && previous && (
          <RollbackButton
            service={service}
            to={previous.id}
            small
            disabled={rollingBack}
            onConfirm={() => onRollback(previous.id)}
          >
            Roll back to #{shortId(previous.id)}
          </RollbackButton>
        )}
      </div>
    </Card>
  );
};
