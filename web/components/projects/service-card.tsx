import { formatValue } from "@/components/charts/format";
import { HistoryState } from "@/components/charts/history-state";
import { Sparkline } from "@/components/charts/sparkline";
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
import { cx } from "@/lib/cx";
import { deploymentLook, isBusy } from "@/lib/states";
import { shortId } from "@/lib/uuid";
import type { HistoryLine, ServiceSummary } from "./data";
import { ShortSha, Tile } from "./parts";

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

// One service of a project as a card: its source and state, where it runs,
// its figures now and over the range, and its newest deploy.
export const ServiceCard = ({
  service,
  latest,
  cells,
  servers,
  spark,
  history,
  step,
  quiet,
  range
}: {
  service: ServiceSummary;
  latest: Deployment | undefined;
  cells: Cell[];
  servers: BoardServer[];
  spark: Record<"cpu" | "memory" | "requests", HistoryLine | undefined>;
  history: Parameters<typeof HistoryState>[0]["query"];
  // The series' step, seconds: "now" is the newest complete one.
  step: number | undefined;
  // The page says once that history is unavailable; a card stays quiet.
  quiet: boolean;
  range: string;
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

        <div className={cx("mt-auto", quiet && "hidden")}>
          <HistoryState query={history}>
            {() => (
              <div className="flex flex-col gap-1.5">
                <span className="text-xs text-ink-faint">
                  Now, and the last {range}
                </span>
                <div className="grid grid-cols-3 gap-3">
                  {(
                    [
                      ["CPU", spark.cpu, "1", "cores"],
                      ["Memory", spark.memory, "3", "bytes"],
                      ["Requests", spark.requests, "2", "req/min"]
                    ] as const
                  ).map(([label, line, tone, unit]) => {
                    const now =
                      line && step != null ? nowOf(line.points, step) : null;
                    return (
                      <div
                        key={label}
                        className="flex min-w-0 flex-col gap-0.5"
                      >
                        <div className="flex justify-between gap-1.5 text-xs text-ink-muted">
                          <span>{label}</span>
                          <span className="font-medium text-ink">
                            {line ? (
                              formatValue(now, unit)
                            ) : label === "Requests" ? (
                              "no HTTP"
                            ) : (
                              <NoValue />
                            )}
                          </span>
                        </div>
                        <Sparkline
                          points={line?.points ?? []}
                          tone={line ? tone : "line"}
                          className="block h-7 w-full"
                          label={`${service.name} ${label.toLowerCase()} over ${range}${line ? `, now ${formatValue(now, unit)}` : ""}`}
                        />
                      </div>
                    );
                  })}
                </div>
              </div>
            )}
          </HistoryState>
        </div>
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
