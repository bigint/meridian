import { errorTone, formatValue } from "@/components/charts/format";
import { HistoryState } from "@/components/charts/history-state";
import { StatGrid, StatTile } from "@/components/charts/stat-tile";
import { wentLive } from "@/components/service/deployment";
import { NoValue } from "@/components/ui/text";
import type { components } from "@/lib/api/schema";
import { isBusy } from "@/lib/states";
import { change, type ServiceSummary, tally, tileOf } from "./data";

type HistorySummary = components["schemas"]["HistorySummary"];
type Deployment = components["schemas"]["Deployment"];
type Read<T> = { error: unknown; data: T | undefined };

const DAY = 86_400_000;
// The week's deploy count reads the newest this many fleet-wide.
export const RECENT = 100;

// The projects page's figures: services, the fleet's day of requests and
// errors, and the week's deploys.
export const ProjectsSummary = ({
  services,
  fleet,
  deploys,
  unavailable
}: {
  services: readonly ServiceSummary[];
  fleet: Read<HistorySummary>;
  deploys: readonly Deployment[];
  // History is unavailable (ClickHouse isn't answering): no request or
  // error tiles.
  unavailable: boolean;
}) => {
  const { active, busy, failed } = tally(services);
  const capped = deploys.length >= RECENT;
  const week = deploys.filter(
    (d) => Date.now() - Date.parse(d.created_at) < 7 * DAY
  );
  const weekFailed = week.filter((d) => d.status === "failed").length;
  // Went live: still active, or since replaced by a newer deploy.
  const weekOk = week.filter(wentLive).length;
  const weekBusy = week.filter((d) => isBusy(d.status)).length;
  const perDay = Array.from({ length: 7 }, (_, i) => {
    const start = Date.now() - (7 - i) * DAY;
    return week.filter((d) => {
      const t = Date.parse(d.created_at);
      return t >= start && t < start + DAY;
    }).length;
  });
  const requests = tileOf(fleet.data, "requests");
  const errors = tileOf(fleet.data, "error_rate");
  return (
    <StatGrid label="Summary">
      <StatTile
        label="Services"
        value={services.length}
        delta={{ text: `${active} active`, tone: "flat" }}
        tone="ok"
        note={`${busy} deploying · ${failed} failed`}
      />
      {!unavailable && (
        <>
          <HistoryTile
            label="Requests"
            read={fleet}
            render={() => (
              <StatTile
                label="Requests"
                value={formatValue(requests?.value, "count")}
                delta={change(requests, "up")}
                spark={requests?.spark ?? []}
                note="last 24h, vs. the day before"
              />
            )}
          />
          <HistoryTile
            label="Error rate"
            read={fleet}
            render={() => (
              <StatTile
                label="Error rate"
                value={formatValue(errors?.value, "percent")}
                delta={change(errors, "down")}
                spark={errors?.spark ?? []}
                tone={errorTone(errors?.value)}
                note="5xx, last 24h"
              />
            )}
          />
        </>
      )}
      <StatTile
        label="Deploys this week"
        value={`${week.length}${capped ? "+" : ""}`}
        delta={{ text: `${weekOk} went live`, tone: "flat" }}
        spark={perDay}
        tone="2"
        note={`${weekFailed} failed${weekBusy > 0 ? ` · ${weekBusy} in progress` : ""}`}
      />
    </StatGrid>
  );
};

// A tile that reads history: the tile with data, a spinner while it loads.
const HistoryTile = <T,>({
  label,
  read,
  render
}: {
  label: string;
  read: Read<T>;
  render: () => React.ReactNode;
}) => {
  if (read.data !== undefined) return render();
  return (
    <StatTile label={label} value={<NoValue />}>
      <HistoryState query={{ ...read, data: undefined }}>
        {() => null}
      </HistoryState>
    </StatTile>
  );
};
