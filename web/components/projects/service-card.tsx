import { formatValue } from "@/components/charts/format";
import { PinnedImage } from "@/components/deployment/image";
import { DeploymentStatus } from "@/components/deployment-status";
import { Icon } from "@/components/icon";
import { Link } from "@/components/link";
import { TimeAgo } from "@/components/page";
import { nowOf } from "@/components/service/window";
import { Facts } from "@/components/ui/facts";
import { StatusDot } from "@/components/ui/status";
import { NoValue, Truncate } from "@/components/ui/text";
import type { components } from "@/lib/api/schema";
import { deploymentLook, isBusy } from "@/lib/states";
import { shortId } from "@/lib/uuid";
import type { HistoryLine, ServiceSummary } from "./data";
import { Tile } from "./parts";

type Deployment = components["schemas"]["Deployment"];
type Cell = components["schemas"]["BoardCell"];
type BoardServer = components["schemas"]["BoardServer"];

// Where a service comes from, in one line: the image, or the repository,
// branch and root directory.
const sourceLine = (src: ServiceSummary["source"]): string => {
  if (src.kind === "image") return src.image ?? "";
  const root = src.root_dir && src.root_dir !== "/" ? ` · ${src.root_dir}` : "";
  return `${src.repo} · ${src.branch}${root}`;
};

// A commit or image version cut to 7, with the whole of it as a tooltip
// the keyboard reaches too.
const ShortSha = ({ sha }: { sha: string }) => {
  return (
    // biome-ignore lint/a11y/noNoninteractiveTabindex: focus is how a keyboard reads the full version
    <code data-tooltip={sha} tabIndex={0}>
      {sha.slice(0, 7)}
    </code>
  );
};

export type Spark = Record<
  "cpu" | "memory" | "requests",
  HistoryLine | undefined
>;

// One service of a project as a card: its source and state, where it runs,
// its figures now, and its newest deploy. Their charts are on the Metrics
// tab.
export const ServiceCard = ({
  service,
  latest,
  cells,
  servers,
  spark,
  step
}: {
  service: ServiceSummary;
  latest: Deployment | undefined;
  cells: Cell[];
  servers: BoardServer[];
  // The service's lines, or null while history is loading or unavailable:
  // the page says once why it has none.
  spark: Spark | null;
  // The series' step, seconds: "now" is the newest complete one.
  step: number | undefined;
}) => {
  const src = service.source;
  const drift = cells.filter((c) => c.state === "drifted");
  const name = (id: string) => servers.find((s) => s.id === id)?.short_name;
  const runsOn = cells.filter((c) => c.state !== "missing");
  const deploying = isBusy(service.status);
  const latestLook = latest ? deploymentLook(latest.status) : undefined;
  const message = latest?.commit_message?.split("\n")[0] ?? "";
  return (
    <article className="flex flex-col rounded-card border border-line bg-canvas">
      <div className="flex flex-1 flex-col gap-3 p-4">
        <div className="flex items-start gap-2.5">
          <Tile
            icon={src.kind === "image" ? "image" : "repo"}
            label={src.kind === "image" ? "Docker image" : "GitHub repository"}
          />
          <div className="flex min-w-0 flex-1 flex-col gap-0.5">
            <Link
              href={`/services/${service.id}`}
              className="truncate text-sm font-semibold"
            >
              {service.name}
            </Link>
            <Truncate
              text={sourceLine(src)}
              mono
              className="text-xs text-ink-muted"
            />
          </div>
          <DeploymentStatus status={service.status} />
        </div>

        {deploying && latest && latestLook && (
          <p className="flex flex-wrap items-center justify-between gap-2 text-xs text-ink-muted">
            <span>
              Deploy #{shortId(latest.id)} is {latestLook.label.toLowerCase()}
            </span>
            <Link href={`/deployments/${latest.id}`}>Build log</Link>
          </p>
        )}

        {drift.length > 0 && (
          <p className="flex items-center gap-1.5 text-xs text-warn">
            <Icon name="warn" className="size-3.5 shrink-0" />
            <span>
              Drifted on{" "}
              {drift.map((c) => name(c.server_id) ?? c.server_id).join(", ")}
              {drift[0]?.version && (
                <>
                  : runs <ShortSha sha={drift[0].version} />
                  {drift[0].release && (
                    <>
                      , should run <ShortSha sha={drift[0].release} />
                    </>
                  )}
                </>
              )}
            </span>
          </p>
        )}

        <Facts className="text-xs">
          <dt>Domain</dt>
          <dd>
            {service.domain ? (
              <a href={`https://${service.domain}`} className="font-mono">
                {service.domain}
              </a>
            ) : (
              <span className="text-ink-muted">None yet</span>
            )}
          </dd>
          <dt>Runs on</dt>
          <dd>
            {runsOn.length === 0 ? (
              <span className="text-ink-muted">Nowhere yet</span>
            ) : (
              runsOn.map((c) => (
                <Link
                  key={c.server_id}
                  href={`/servers/${c.server_id}`}
                  className="me-2"
                >
                  {name(c.server_id) ?? `server #${shortId(c.server_id)}`}
                </Link>
              ))
            )}
          </dd>
        </Facts>

        {spark && (
          <dl className="mt-auto grid grid-cols-3 gap-3 text-xs">
            {(
              [
                ["CPU", spark.cpu, "cores"],
                ["Memory", spark.memory, "bytes"],
                ["Requests", spark.requests, "req/min"]
              ] as const
            ).map(([label, line, unit]) => (
              <div key={label} className="flex min-w-0 flex-col gap-0.5">
                <dt className="text-ink-muted">{label}</dt>
                <dd className="font-medium">
                  {line ? (
                    formatValue(
                      step != null ? nowOf(line.points, step) : null,
                      unit
                    )
                  ) : label === "Requests" ? (
                    <span className="font-normal text-ink-muted">no HTTP</span>
                  ) : (
                    <NoValue />
                  )}
                </dd>
              </div>
            ))}
          </dl>
        )}
      </div>
      <div className="flex items-center gap-2 border-t border-line px-4 py-2.5 text-xs text-ink-muted">
        {latest && latestLook ? (
          <>
            <StatusDot tone={latestLook.tone} label={latestLook.label} />
            <Link
              href={`/deployments/${latest.id}`}
              className="font-medium text-ink"
            >
              #{shortId(latest.id)}
            </Link>
            {latest.commit_sha ? (
              <>
                <ShortSha sha={latest.commit_sha} />
                {message && (
                  <Truncate text={message} className="min-w-0 flex-1" />
                )}
              </>
            ) : (
              latest.image && (
                <PinnedImage image={latest.image} className="flex-1" />
              )
            )}
            <span className="ms-auto shrink-0">
              <TimeAgo time={latest.created_at} />
            </span>
          </>
        ) : (
          <span>No deploys yet</span>
        )}
      </div>
    </article>
  );
};
