import { useMemo, useRef, useState } from "react";
import { Chart } from "@/components/charts/chart";
import type { Range } from "@/components/charts/format";
import { HistoryState } from "@/components/charts/history-state";
import { explorerHref, type Filters } from "@/components/explorer/filters";
import { Icon } from "@/components/icon";
import type { Level } from "@/components/logs/levels";
import { ExplorerLink } from "@/components/logs/parts";
import { levelSeries } from "@/components/logs/volume";
import { Spinner, settled } from "@/components/pending";
import type { Deployment } from "@/components/service/deployment";
import { Button } from "@/components/ui/button";
import { CardHeader } from "@/components/ui/card";
import { chipClass } from "@/components/ui/chip";
import { Segmented, segmentClass } from "@/components/ui/segmented";
import type { components } from "@/lib/api/schema";
import { cx } from "@/lib/cx";
import { formatNumber, pluralize } from "@/lib/text";
import { useLive } from "@/lib/use-live";
import { shortId } from "@/lib/uuid";
import { RuntimeTable, when } from "./runtime-table";
import { card } from "./summary";
import {
  MAX_LIVE,
  MAX_STORED,
  SPANS,
  type Span,
  useRuntimeLines
} from "./use-runtime-lines";

type LogView = components["schemas"]["LogView"];

// The chart kit's range for a span: the nearest one, for its time labels.
const chartRange: Record<Span, Range> = {
  "15m": "1h",
  "1h": "1h",
  "6h": "6h",
  "24h": "24h",
  "7d": "7d",
  "30d": "30d"
};

const keyTone: Record<string, string> = {
  info: "bg-chart-1",
  debug: "bg-mute",
  warn: "bg-warn",
  error: "bg-bad"
};

// A deployment's runtime logs, newest first: its stored lines over a span
// (logs{deployment=<id>}), and while it runs, its containers' lines live on
// top.
export const RuntimeLogs = ({
  d,
  service,
  live,
  days
}: {
  d: Deployment;
  service: { id: string; name: string; project: { id: string } };
  // The service's live view, when this deployment is the one running.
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
  const { span, first, total, before, full, older, following, dropped, gap } =
    lines;
  const all = lines.lines;
  const shown = useMemo(
    () => (hide.size ? all.filter((l) => !hide.has(l.level)) : all),
    [all, hide]
  );
  const long = (SPANS.find(([s]) => s === span)?.[2] ?? 0) >= 86_400;

  // Until the first stored page has answered, the card holds a spinner, and
  // then shows its chart, its table and its foot together, so the chart
  // landing above the table doesn't push it down. After that a new range
  // reads in place.
  const [ready, setReady] = useState(false);
  if (!ready && settled([first])) setReady(true);

  const scroller = useRef<HTMLDivElement>(null);
  const scrolled = (el: HTMLDivElement) => {
    if (el.scrollHeight - el.scrollTop - el.clientHeight < 48)
      void lines.loadOlder();
  };

  return (
    <div className="flex flex-col gap-2">
      {live && (
        <LiveFeed
          view={live}
          onBatch={lines.received}
          onConnect={lines.connected}
        />
      )}
      <section className={card} aria-labelledby="h-runtime">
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
          {/* Kept in place, unseen, until the first page answers, so the
              header doesn't grow when they show. */}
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
              <div className="flex flex-wrap items-center gap-2">
                <span
                  className={cx(chipClass(), "font-mono text-xs text-ink")}
                  data-tooltip="Fixed to this deployment"
                  // biome-ignore lint/a11y/noNoninteractiveTabindex: focus is how a keyboard reads the tooltip
                  tabIndex={0}
                >
                  <Icon name="logs" className="text-ink-subtle" />
                  Deployment #{shortId(d.id)}
                </span>
                <Segmented role="group" aria-label="Time range">
                  {SPANS.map(([value, label]) => (
                    <button
                      key={value}
                      type="button"
                      className={segmentClass()}
                      aria-pressed={span === value}
                      onClick={() => lines.pick(value)}
                    >
                      {label}
                    </button>
                  ))}
                </Segmented>
                {live && (
                  <button
                    type="button"
                    className={cx(chipClass(true), "ms-auto")}
                    aria-pressed={following}
                    data-tooltip={`Live lines from every running container of ${service.name}`}
                    onClick={() => lines.follow(!following)}
                  >
                    {following ? (
                      <span
                        className="size-2 rounded-full bg-ok"
                        aria-hidden="true"
                      />
                    ) : (
                      <Icon name="pause" />
                    )}
                    {following ? "Live" : "Paused"}
                  </button>
                )}
              </div>
              <HistoryState query={first}>
                {(result) => {
                  const { series, totals } = levelSeries(result);
                  return (
                    <div className="flex flex-col gap-2">
                      <Chart
                        title="Log lines by level"
                        kind="bars"
                        unit="count"
                        series={series.filter((s) => !hide.has(s.key as Level))}
                        range={chartRange[span]}
                        from={result.from}
                        to={result.to}
                        height={56}
                        bare
                      />
                      {/* biome-ignore lint/a11y/useSemanticElements: a group of toggle buttons outside any form, so not a fieldset */}
                      <div
                        className="flex flex-wrap gap-1.5"
                        role="group"
                        aria-label="Levels"
                      >
                        {series.map((s) => (
                          <button
                            key={s.key}
                            type="button"
                            className={cx(chipClass(true), "h-6 text-xs")}
                            aria-pressed={!hide.has(s.key as Level)}
                            onClick={() =>
                              setHide((was) => {
                                const next = new Set(was);
                                if (!next.delete(s.key as Level))
                                  next.add(s.key as Level);
                                return next;
                              })
                            }
                          >
                            <span
                              className={cx(
                                "h-1 w-2.5 rounded-full",
                                keyTone[s.key] ?? "bg-chart-1"
                              )}
                              aria-hidden="true"
                            />
                            {s.key}{" "}
                            <b className="font-semibold text-ink">
                              {formatNumber(totals[s.key] ?? 0)}
                            </b>
                          </button>
                        ))}
                      </div>
                    </div>
                  );
                }}
              </HistoryState>
            </div>
            {!following && lines.waiting > 0 && (
              <div className="flex justify-center border-t border-line p-2">
                <Button
                  type="button"
                  variant="plain"
                  size="small"
                  onClick={lines.resume}
                >
                  <Icon name="upload" />
                  Load newer ({formatNumber(lines.waiting)})
                  {dropped.waiting > 0 &&
                    ` · ${formatNumber(dropped.waiting)} more came and went`}
                </Button>
              </div>
            )}
            <div
              ref={scroller}
              className="max-h-[32rem] overflow-auto border-t border-line [overflow-anchor:none]"
              onScroll={(e) => scrolled(e.currentTarget)}
            >
              <RuntimeTable
                lines={shown}
                long={long}
                service={service}
                scroller={scroller}
                empty={
                  first.isPending
                    ? "Reading the stored lines…"
                    : live
                      ? "No lines in this range yet. New lines show here as they come."
                      : "No lines in this range."
                }
              />
              {full && before && (
                <p className="p-3 text-center text-xs text-ink-muted">
                  The table stops at {formatNumber(MAX_STORED)} stored rows.
                  Open in explorer for the rest.
                </p>
              )}
              {gap && (
                <p className="p-3 text-center text-xs text-ink-muted">
                  Not every row logged between {when(gap.from, long)} and{" "}
                  {when(gap.to, long)} UTC is shown. Open in explorer to read
                  them.
                </p>
              )}
              {dropped.fresh > 0 && (
                <p className="p-3 text-center text-xs text-ink-muted">
                  {pluralize(dropped.fresh, "older live line")}{" "}
                  {dropped.fresh === 1 ? "was" : "were"} let go: the table keeps
                  the newest {formatNumber(MAX_LIVE)}.
                </p>
              )}
              {older === "loading" && (
                <p className="p-3 text-center text-xs text-ink-muted">
                  Loading older rows…
                </p>
              )}
              {older === "failed" && (
                <p className="p-3 text-center text-xs text-ink-muted">
                  Meridian couldn&apos;t load older rows.{" "}
                  <button
                    type="button"
                    className="text-accent underline decoration-ink-subtle underline-offset-2 hover:decoration-current"
                    onClick={() => void lines.loadOlder()}
                  >
                    Try again
                  </button>
                </p>
              )}
            </div>
            <div className="flex flex-wrap items-center gap-3 border-t border-line px-4 py-2.5 text-xs text-ink-muted">
              <span>
                {`Showing the newest ${formatNumber(shown.length)}${total != null ? ` of ${formatNumber(total)}` : ""} rows.${before && !full ? " Scrolling to the end loads older rows." : ""}`}
              </span>
              <span className="ms-auto">
                {live
                  ? `Live from every running container of ${service.name}: ${live.sources.map((s) => s.title).join(", ")}`
                  : `Deployment #${shortId(d.id)}`}{" "}
                · {`stored${days ? ` for ${days} days` : ""}`}
              </span>
            </div>
          </>
        ) : (
          <Spinner />
        )}
      </section>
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

// Hands the live view's batches on; renders nothing.
const LiveFeed = ({
  view,
  onBatch,
  onConnect
}: {
  view: LogView;
  onBatch: (data: unknown) => void;
  onConnect: () => void;
}) => {
  useLive({ stream: view.stream, grant: view.grant }, onBatch, (status) => {
    if (status === "connected") onConnect();
  });
  return null;
};
