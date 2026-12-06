import { type UseQueryResult, useQuery } from "@tanstack/react-query";
import { RANGE_NOTE, type Range } from "@/components/charts/format";
import { HistoryState, historyCode } from "@/components/charts/history-state";
import { RangePicker, useRange } from "@/components/charts/range-picker";
import { useCrumbs } from "@/components/crumbs";
import { PageHeader } from "@/components/page";
import { Spinner, settled } from "@/components/pending";
import { ByService } from "@/components/traffic/by-service";
import { TrafficCharts } from "@/components/traffic/charts";
import { useServiceFilter } from "@/components/traffic/filter";
import { RequestsView } from "@/components/traffic/requests-view";
import { type Series, shortenedMessages } from "@/components/traffic/series";
import { Tiles } from "@/components/traffic/summary";
import { TopCountries, TopStatuses } from "@/components/traffic/top-lists";
import { Tabs } from "@/components/ui/tabs";
import { queries } from "@/lib/api/queries";
import { useSearchParams } from "@/lib/navigation";
import { pluralize } from "@/lib/text";
import { shortId } from "@/lib/uuid";

// The page's two tabs: the stored history, and the requests live.
export type TrafficTab = "overview" | "live";

// The tabs keep the address's range and service, so switching shows the
// same slice of traffic.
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
  const [serviceId, setServiceId] = useServiceFilter();

  // Always the whole fleet: it names the services the filter offers.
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

  // The header names the proxies the live read found and the filter the
  // services the history did, so the page waits for both.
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
      >
        <label className="flex items-center gap-2 text-xs font-medium text-ink-muted">
          Service
          <select
            value={serviceId ?? ""}
            onChange={(e) => setServiceId(e.target.value || null)}
          >
            <option value="">All services</option>
            {serviceId && !services.some((l) => l.group === serviceId) && (
              <option value={serviceId}>Service #{shortId(serviceId)}</option>
            )}
            {services.map((l) => (
              <option key={l.group} value={l.group ?? ""}>
                {l.label}
              </option>
            ))}
          </select>
        </label>
      </PageHeader>

      <TrafficTabs tab={tab} />

      {tab === "live" ? (
        <RequestsView
          key={serviceId}
          view={view}
          error={live.error}
          onRetry={() => void live.refetch()}
          names={names}
          serviceId={serviceId}
        />
      ) : (
        <Overview
          range={range}
          setRange={setRange}
          serviceId={serviceId}
          byService={byService}
        />
      )}
    </div>
  );
};

// Overview: the tiles, charts and tops of the range, from ClickHouse.
const Overview = ({
  range,
  setRange,
  serviceId,
  byService
}: {
  range: Range;
  setRange: (range: Range) => void;
  serviceId: string | null;
  byService: UseQueryResult<Series>;
}) => {
  const scope = serviceId
    ? ({ scope: "service", id: serviceId } as const)
    : ({ scope: "fleet" } as const);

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
  const errorsByService = useQuery({
    ...queries.historySeries({
      scope: "fleet",
      range,
      metrics: "error_rate",
      by: "service"
    }),
    enabled: !serviceId
  });
  const countries = useQuery(
    queries.historyTop({ ...scope, range, by: "country", limit: 8 })
  );
  const statuses = useQuery(
    queries.historyTop({ ...scope, range, by: "status", limit: 8 })
  );

  const total = summary.data?.tiles.find((t) => t.key === "requests")?.value;
  // What the stored data can't cover of the range asked, said once.
  const shortened = shortenedMessages(
    [summary, status, latency, egress, byService].flatMap(
      (r) => r.data?.warnings ?? []
    )
  );
  const unavailable = historyCode(summary.error) !== null;

  if (unavailable) return <HistoryState query={summary}>{null}</HistoryState>;
  // The tiles, charts and tops show together, once all have answered.
  if (
    !settled([
      summary,
      status,
      latency,
      egress,
      errorsByService,
      countries,
      statuses
    ])
  )
    return <Spinner />;

  return (
    <>
      <div className="flex flex-wrap items-center gap-3">
        <RangePicker value={range} onChange={setRange} />
        <span className="text-xs text-ink-muted">{RANGE_NOTE[range]}</span>
        {shortened.length > 0 && (
          <span className="text-xs text-ink-faint">
            {shortened.join("; ")}, so the charts start later than the range.
          </span>
        )}
      </div>
      <Tiles read={summary} range={range} />
      <TrafficCharts
        range={range}
        status={status}
        latency={latency}
        service={serviceId ? null : byService}
        egress={egress}
        p95={summary.data?.tiles.find((t) => t.key === "p95")?.value ?? null}
      />
      <div className="grid grid-cols-auto-lg items-start gap-4">
        {!serviceId && (
          <ByService
            requests={byService}
            errors={errorsByService}
            range={range}
          />
        )}
        <TopCountries read={countries} total={total ?? null} range={range} />
        <TopStatuses read={statuses} total={total ?? null} range={range} />
      </div>
    </>
  );
};
