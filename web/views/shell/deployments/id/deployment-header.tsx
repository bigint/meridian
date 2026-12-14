import { ActorAvatar } from "@/components/avatar";
import { DeploymentStatus } from "@/components/deployment-status";
import { Icon } from "@/components/icon";
import { Badge, TimeAgo } from "@/components/page";
import {
  type Deployment,
  kindWords,
  median,
  toLive,
  took
} from "@/components/service/deployment";
import { Truncate } from "@/components/ui/text";
import type { ServiceDetail } from "@/lib/api/types";
import { duration } from "@/lib/time";
import { shortId } from "@/lib/uuid";

const via: Record<Deployment["kind"], string> = {
  push: "pushed to GitHub",
  manual: "deployed by hand",
  rollback: "rolled back",
  redeploy: "redeployed"
};

export const DeploymentHeader = ({
  d,
  service,
  deployments,
  children
}: {
  d: Deployment;
  service: ServiceDetail;
  deployments: Deployment[];
  children: React.ReactNode;
}) => {
  const [subject = "", ...rest] = (d.commit_message ?? "").split("\n");
  const body = rest.join("\n").trim();
  const source = service.settings.source;
  const length = took(d);
  const typical = median(deployments.map((x) => toLive(x, deployments)));
  return (
    <header className="flex flex-wrap items-start gap-x-6 gap-y-4">
      <div className="flex min-w-0 flex-1 basis-120 flex-col gap-2">
        <div className="flex flex-wrap items-center gap-2">
          <DeploymentStatus status={d.status} />
          <Badge>{kindWords[d.kind]}</Badge>
          {subject && (
            <span className="font-mono text-xs text-ink-muted">
              #{shortId(d.id)}
            </span>
          )}
        </div>
        {subject ? (
          <h1
            className="truncate text-xl/7 font-semibold tracking-tight"
            data-tooltip={subject}
            // biome-ignore lint/a11y/noNoninteractiveTabindex: focus is how a keyboard reads the cut-off title
            tabIndex={0}
          >
            {subject}
          </h1>
        ) : (
          <h1 className="text-xl/7 font-semibold tracking-tight">
            Deployment #{shortId(d.id)}
          </h1>
        )}
        {body && (
          <Truncate
            text={body}
            lines={2}
            className="max-w-prose text-ink-muted"
          />
        )}
        <div className="flex flex-wrap items-center gap-x-3.5 gap-y-1 text-ink-muted [&_a]:text-ink [&_a]:underline [&_a]:decoration-ink-subtle [&_a]:underline-offset-2 [&_a:hover]:decoration-current">
          <span className="inline-flex items-center gap-1.5">
            <ActorAvatar actor={d.actor} email={d.actor_email} />
            <span className="text-ink">{d.actor ?? "Meridian"}</span>
            {via[d.kind]}
          </span>
          {d.commit_sha && (
            <span className="inline-flex items-center gap-1 icons:size-3.5">
              <Icon name="repo" />
              {source.kind === "repo" ? (
                <>
                  <a
                    href={`https://github.com/${source.repo}/commit/${d.commit_sha}`}
                    className="font-mono"
                    target="_blank"
                    rel="noreferrer"
                  >
                    {d.commit_sha.slice(0, 7)}
                  </a>{" "}
                  on <span className="font-mono text-ink">{source.branch}</span>
                </>
              ) : (
                <span className="font-mono">{d.commit_sha.slice(0, 7)}</span>
              )}
            </span>
          )}
          <TimeAgo time={d.created_at} />
          {length != null && (
            <span>
              took <b className="font-semibold text-ink">{duration(length)}</b>
              {typical != null && ` · median ${duration(typical)}`}
            </span>
          )}
        </div>
      </div>
      <div className="flex flex-wrap items-center gap-2">{children}</div>
    </header>
  );
};
