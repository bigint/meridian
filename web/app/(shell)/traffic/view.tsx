"use client";

import { useQuery } from "@tanstack/react-query";
import { HistoryState, historyCode } from "@/components/charts/history-state";
import {
  RANGE_NOTE,
  RangePicker,
  useRange
} from "@/components/charts/range-picker";
import { useCrumbs } from "@/components/crumbs";
import {
  EmptyState,
  PageHeader,
  Section,
  SectionHeader,
  SectionTitle
} from "@/components/page";
import { Pending } from "@/components/pending";
import { ByService } from "@/components/traffic/by-service";
import { TrafficCharts } from "@/components/traffic/charts";
import { useServiceFilter } from "@/components/traffic/filter";
import { LiveTail } from "@/components/traffic/live-tail";
import { shortenedMessages } from "@/components/traffic/series";
import { StoredRequests } from "@/components/traffic/stored-requests";
import { Tiles } from "@/components/traffic/summary";
import {
  TopCountries,
  TopPaths,
  TopStatuses
} from "@/components/traffic/top-lists";
import { queries } from "@/lib/api/queries";
import { pluralize } from "@/lib/text";

// Every app's requests at once: the stored history (charts, tops, stored
// requests) and Torii's live tail across the fleet.
export function TrafficView() {
  useCrumbs([{ label: "Traffic" }]);
  const [range, setRange] = useRange();
  const [serviceId, setServiceId] = useServiceFilter();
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
  // Always the whole fleet: it names the services the filter offers.
  const fleet = { scope: "fleet" } as const;
  const byService = useQuery(
    queries.historySeries({
      ...fleet,
      range,
      metrics: "requests",
      by: "service"
    })
  );
  const errorsByService = useQuery({
    ...queries.historySeries({
      ...fleet,
      range,
      metrics: "error_rate",
      by: "service"
    }),
    enabled: !serviceId
  });
  const p95ByService = useQuery({
    ...queries.historySeries({
      ...fleet,
      range,
      metrics: "p95",
      by: "service"
    }),
    enabled: !serviceId
  });
  const paths = useQuery(
    queries.historyTop({ ...scope, range, by: "path", limit: 10 })
  );
  const countries = useQuery(
    queries.historyTop({ ...scope, range, by: "country", limit: 8 })
  );
  const statuses = useQuery(
    queries.historyTop({ ...scope, range, by: "status", limit: 8 })
  );
  const live = useQuery(queries.traffic());

  const services = (byService.data?.series ?? []).filter(
    (l) => l.group && l.group !== "other"
  );
  // Service names by id, for the live tail.
  const names = new Map(
    services.map((l) => [Number(l.group), l.label] as const)
  );
  const total = summary.data?.tiles.find((t) => t.key === "requests")?.value;
  // What the stored data can't cover of the range asked, said once.
  const shortened = shortenedMessages(
    [summary, status, latency, egress, byService].flatMap(
      (r) => r.data?.warnings ?? []
    )
  );
  const off = historyCode(summary.error) !== null;

  const view = live.data;
  const n = view?.sources.length ?? 0;
  const where =
    view && n < view.proxy_servers
      ? `the first ${n} of ${view.proxy_servers} servers`
      : pluralize(n, "server");

  return (
    <>
      <PageHeader
        title="Traffic"
        meta={view ? `Every app, through Torii on ${where}` : undefined}
      >
        <label className="flex items-center gap-2 text-xs font-medium text-ink-muted">
          Service
          <select
            value={serviceId ?? ""}
            onChange={(e) =>
              setServiceId(e.target.value ? Number(e.target.value) : null)
            }
          >
            <option value="">All services</option>
            {serviceId &&
              !services.some((l) => Number(l.group) === serviceId) && (
                <option value={serviceId}>Service {serviceId}</option>
              )}
            {services.map((l) => (
              <option key={l.group} value={l.group ?? ""}>
                {l.label}
              </option>
            ))}
          </select>
        </label>
      </PageHeader>

      {!off && (
        <div className="flex flex-wrap items-center gap-3">
          <RangePicker value={range} onChange={setRange} />
          <span className="text-xs text-ink-muted">{RANGE_NOTE[range]}</span>
          {shortened.length > 0 && (
            <span className="text-xs text-ink-faint">
              {shortened.join("; ")}, so the charts start later than the range.
            </span>
          )}
        </div>
      )}

      {off ? (
        <HistoryState query={summary}>{null}</HistoryState>
      ) : (
        <>
          <Tiles read={summary} range={range} />
          <TrafficCharts
            range={range}
            status={status}
            latency={latency}
            service={serviceId ? null : byService}
            egress={egress}
            p95={
              summary.data?.tiles.find((t) => t.key === "p95")?.value ?? null
            }
          />
          <div className="grid grid-cols-[repeat(auto-fit,minmax(min(460px,100%),1fr))] items-start gap-4">
            {!serviceId && (
              <ByService
                requests={byService}
                errors={errorsByService}
                p95={p95ByService}
                range={range}
              />
            )}
            <TopPaths read={paths} range={range} />
            <TopCountries
              read={countries}
              total={total ?? null}
              range={range}
            />
            <TopStatuses read={statuses} total={total ?? null} range={range} />
          </div>
          {summary.data && (
            <StoredRequests
              key={`${serviceId}:${range}`}
              serviceId={serviceId}
              range={range}
            />
          )}
        </>
      )}

      <Section aria-labelledby="traffic-live-tail">
        <SectionHeader>
          <SectionTitle id="traffic-live-tail">Live tail</SectionTitle>
        </SectionHeader>
        {view ? (
          n > 0 ? (
            <LiveTail view={view} names={names} />
          ) : (
            <EmptyState title="No Torii reported" icon="traffic">
              Traffic appears here once an agent reports Torii on a server.
            </EmptyState>
          )
        ) : (
          <Pending queries={[live]} />
        )}
      </Section>
    </>
  );
}
