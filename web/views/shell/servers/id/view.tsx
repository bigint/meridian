import { RANGE_NOTE } from "@/components/charts/format";
import { RangePicker, useRange } from "@/components/charts/range-picker";
import { Spinner, settled } from "@/components/pending";
import {
  HostCharts,
  HostTiles,
  TrafficCard,
  useHostReads
} from "@/components/servers/host-history";
import { Alert } from "@/components/ui/alert";
import { formatNumber } from "@/lib/text";
import { useServer, useServerCrumbs } from "./frame";
import { HeaviestContainers } from "./heaviest";
import { sourceTrouble } from "./log-shipping";

export const ServerView = () => {
  const server = useServer();
  useServerCrumbs();
  const [range, setRange] = useRange();
  const reads = useHostReads(server.id, range);

  const logsSource = server.log_shipping;
  const logsStale = sourceTrouble(logsSource);

  return (
    <>
      {logsStale && (
        <Alert
          tone="warn"
          title="Logs aren't all being stored from this server."
        >
          <p>
            {logsSource?.last_error
              ? `${logsSource.last_error} `
              : `${formatNumber(logsSource?.rows_dropped_1h ?? 0)} rows were dropped in the last hour. `}
            Its containers keep running and live logs still work.
          </p>
        </Alert>
      )}

      <div className="flex flex-wrap items-center gap-3">
        <RangePicker value={range} onChange={setRange} />
        <span className="text-xs text-ink-muted">{RANGE_NOTE[range]}</span>
        <span className="ms-auto inline-flex items-center gap-2 text-xs text-ink-muted">
          <span
            aria-hidden="true"
            className="inline-block h-3 w-0 shrink-0 border-s border-dashed border-info"
          />
          Deploys to this server are marked on every chart
        </span>
      </div>

      {settled(reads) ? (
        <>
          <HostTiles id={server.id} range={range} />
          <HostCharts id={server.id} range={range} />
          <TrafficCard id={server.id} range={range} />
          <HeaviestContainers
            id={server.id}
            running={server.running}
            range={range}
          />
        </>
      ) : (
        <Spinner />
      )}
    </>
  );
};
