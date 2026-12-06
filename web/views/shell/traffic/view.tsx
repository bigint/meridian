import { type UseQueryResult, useQuery } from "@tanstack/react-query";
import { RANGE_NOTE, type Range } from "@/components/charts/format";
import { tileOf } from "@/components/charts/history";
import { HistoryState, historyCode } from "@/components/charts/history-state";
import { RangePicker, useRange } from "@/components/charts/range-picker";
import { SummaryTiles } from "@/components/charts/summary-tiles";
import { useCrumbs } from "@/components/crumbs";
import { PageHeader } from "@/components/page";
import { Spinner, settled } from "@/components/pending";
import { WindowNote, windowOf } from "@/components/service/window";
import { TrafficCharts } from "@/components/traffic/charts";
import { RequestsView } from "@/components/traffic/requests-view";
import type { Series } from "@/components/traffic/series";
import {
  TopCountries,
  TopServices,
  TopStatuses
} from "@/components/traffic/top-lists";
import { Tabs } from "@/components/ui/tabs";
import { queries } from "@/lib/api/queries";
import { useSearchParams } from "@/lib/navigation";
import { pluralize } from "@/lib/text";

// The page's two tabs: the stored history, and the requests live.
export type TrafficTab = "overview" | "live";

// The tabs keep the address's range, so switching shows the same slice of
// traffic.
const TrafficTabs = ({ tab }: { tab: TrafficTab }) => {
  const search = useSearchParams().toString();
  const q = search ? `?${search}` : "";
  return (
    <Tabs
      label="Traffic"
      tabs={[
        {
          href: `/traffic${q}`,
          label: "Overview",
          current: tab === "overview"
        },
        { href: `/traffic/live${q}`, label: "Live", current: tab === "live" }
      ]}
    />
  );
};

// Every service's requests at once: Overview is the stored history (charts
// and tops), Live the one list of requests, live from the proxy at the top
// and stored below.
export const TrafficView = ({ tab }: { tab: TrafficTab }) => {
  useCrumbs(
    tab === "live"
      ? [{ label: "Traffic", href: "/traffic" }, { label: "Live" }]
      : [{ label: "Traffic" }]
  );
  const [range, setRange] = useRange();

  const byService = useQuery(
    queries.historySeries({
      scope: "fleet",
      range,
      metrics: "requests",
      by: "service"
    })
  );
  const live = useQuery(queries.traffic());

  const services = (byService.data?.series ?? []).filter(
    (l) => l.group && l.group !== "other"
  );
  // Service names by id, for the requests list.
  const names = new Map(
    services.map((l) => [l.group as string, l.label] as const)
  );

  // The header names the proxies the live read found and the requests list
  // the services the history did, so the page waits for both.
  if (!settled([byService, live])) {
    return (
      <div data-wide="">
        <Spinner />
      </div>
    );
  }

  const view = live.data;
  const n = view?.sources.length ?? 0;
  const where =
    view && n < view.proxy_servers
      ? `the first ${n} of ${view.proxy_servers} servers`
      : pluralize(n, "server");

  return (
    <div data-wide="" className="flex flex-col gap-5">
      <PageHeader
        title="Traffic"
        meta={view ? `Every service, through the proxy on ${where}` : undefined}
      />

      <TrafficTabs tab={tab} />

      {tab === "live" ? (
        <RequestsView
          view={view}
          error={live.error}
          onRetry={() => void live.refetch()}
          names={names}
        />
      ) : (
        <Overview range={range} setRange={setRange} byService={byService} />
      )}
    </div>
  );
};

// Overview: the tiles, charts and tops of the range, from ClickHouse.
const Overview = ({
  range,
  setRange,
  byService
}: {
  range: Range;
  setRange: (range: Range) => void;
  byService: UseQueryResult<Series>;
}) => {
  const scope = { scope: "fleet" } as const;

  const summary = useQuery(queries.historySummary({ ...scope, range }));
  const status = useQuery(
    queries.historySeries({
      ...scope,
      range,
      metrics: "requests",
      by: "status_class"
    })
  );
  const latency = useQuery(
    queries.historySeries({ ...scope, range, metrics: "p50,p95,p99" })
  );
  const egress = useQuery(
    queries.historySeries({ ...scope, range, metrics: "egress" })
  );
  const services = useQuery(
    queries.historyTop({ ...scope, range, by: "service", limit: 8 })
  );
  const countries = useQuery(
    queries.historyTop({ ...scope, range, by: "country", limit: 8 })
  );
  const statuses = useQuery(
    queries.historyTop({ ...scope, range, by: "status", limit: 8 })
  );

  const total = tileOf(summary.data, "requests")?.value;
  // What the stored data can't cover of the range asked, said once.
  const notes = [
    ...new Set(
      [summary, status, latency, egress, byService].flatMap(
        (r) => windowOf(range, r.data).notes
      )
    )
  ];
  const unavailable = historyCode(summary.error) !== null;

  if (unavailable) return <HistoryState query={summary}>{null}</HistoryState>;
  // The tiles, charts and tops show together, once all have answered.
  if (
    !settled([summary, status, latency, egress, services, countries, statuses])
  )
    return <Spinner />;

  return (
    <>
      <div className="flex flex-wrap items-center gap-3">
        <RangePicker value={range} onChange={setRange} />
        <span className="text-xs text-ink-muted">{RANGE_NOTE[range]}</span>
      </div>
      <WindowNote window={{ notes }} />
      <HistoryState query={summary}>
        {(data) => (
          <SummaryTiles
            summary={data}
            window={windowOf(range, data)}
            keys={["requests", "error_rate", "p95", "egress"]}
            label="Traffic summary"
          />
        )}
      </HistoryState>
      <TrafficCharts
        range={range}
        status={status}
        latency={latency}
        service={byService}
        egress={egress}
        p95={tileOf(summary.data, "p95")?.value ?? null}
      />
      <div className="grid grid-cols-auto-lg items-start gap-4">
        <TopServices read={services} total={total ?? null} range={range} />
        <TopCountries read={countries} total={total ?? null} range={range} />
        <TopStatuses read={statuses} total={total ?? null} range={range} />
      </div>
    </>
  );
};
