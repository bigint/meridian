import { useMemo, useState } from "react";
import { explorerHref, type Filters } from "@/components/explorer/filters";
import type { Level } from "@/components/logs/levels";
import { ExplorerLink } from "@/components/logs/parts";
import { Spinner, settled } from "@/components/pending";
import type { Deployment } from "@/components/service/deployment";
import { Button } from "@/components/ui/button";
import { Card, CardHeader } from "@/components/ui/card";
import type { components } from "@/lib/api/schema";
import { cx } from "@/lib/cx";
import { formatNumber, pluralize } from "@/lib/text";
import { shortId } from "@/lib/uuid";
import { RuntimeControls } from "./runtime-controls";
import { RuntimeLevels } from "./runtime-levels";
import { RuntimeRows } from "./runtime-rows";
import { SPANS, useRuntimeLines } from "./use-runtime-lines";

type LogView = components["schemas"]["LogView"];

export const RuntimeLogs = ({
  d,
  service,
  live,
  days
}: {
  d: Deployment;
  service: { id: string; name: string; project: { id: string } };
  live: LogView | null;
  days: number | undefined;
}) => {
  const filters: Filters = { source: "logs", deployment: d.id };
  const [hide, setHide] = useState<ReadonlySet<Level>>(new Set());
  const lines = useRuntimeLines({
    d,
    projectId: service.project.id,
    filters,
    live
  });
  const { span, first, total, tail } = lines;
  const following = !tail.paused;
  const all = lines.lines;
  const shown = useMemo(
    () => (hide.size ? all.filter((l) => !hide.has(l.level)) : all),
    [all, hide]
  );
  const long = (SPANS.find(([s]) => s === span)?.[2] ?? 0) >= 86_400;

  // Spinner until the first page answers, so the chart doesn't push the table down.
  const [ready, setReady] = useState(false);
  if (!ready && settled([first])) setReady(true);

  return (
    <div className="flex flex-col gap-2">
      <Card as="section" aria-labelledby="h-runtime">
        <CardHeader
          id="h-runtime"
          title={
            <>
              Runtime logs
              <span className="text-xs font-normal text-ink-muted">
                · {total == null ? "live" : pluralize(total, "row")}
              </span>
            </>
          }
        >
          {/* Kept in place, unseen, so the header doesn't grow when they show. */}
          <span
            className={cx(
              "inline-flex items-center gap-1.5",
              !first.data && "invisible"
            )}
          >
            <Button
              type="button"
              variant="plain"
              size="small"
              onClick={lines.refresh}
              data-tooltip="Read the newest stored rows again"
            >
              Refresh
            </Button>
            <ExplorerLink
              href={explorerHref(service.project.id, filters, span)}
            />
          </span>
        </CardHeader>
        {ready ? (
          <>
            <div className="flex flex-col gap-3 p-4">
              <RuntimeControls
                deploymentId={d.id}
                serviceName={service.name}
                lines={lines}
                live={live != null}
                following={following}
              />
              <RuntimeLevels
                first={first}
                span={span}
                hide={hide}
                setHide={setHide}
              />
            </div>
            <RuntimeRows
              shown={shown}
              long={long}
              service={service}
              pending={first.isPending}
              live={live != null}
              tail={tail}
              following={following}
            />
            <div className="flex flex-wrap items-center gap-3 border-t border-line px-4 py-2.5 text-xs text-ink-muted">
              <span>
                {`Showing the newest ${formatNumber(shown.length)}${total != null ? ` of ${formatNumber(total)}` : ""} rows.${tail.more ? " Scrolling to the end loads older rows." : ""}`}
              </span>
              <span className="ms-auto">
                {live
                  ? `Live from every running container of ${service.name}: ${live.sources.map((s) => `${s.name} on ${s.server}`).join(", ")}`
                  : `Deployment #${shortId(d.id)}`}{" "}
                · {`stored${days ? ` for ${days} days` : ""}`}
              </span>
            </div>
          </>
        ) : (
          <Spinner />
        )}
      </Card>
      {/* With the card, so the card filling in doesn't push it. */}
      {ready && (
        <p className="text-xs text-ink-muted">
          Live lines come straight from the agent; stored lines go back{" "}
          {days ? `${days} days` : "as far as they're kept"}. The build log
          above is kept apart: Meridian keeps its last 1 MB with the deployment.
        </p>
      )}
    </div>
  );
};
