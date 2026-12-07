import { useQuery } from "@tanstack/react-query";
import { useCallback, useDeferredValue, useMemo, useState } from "react";
import { formatValue } from "@/components/charts/format";
import { historyCode } from "@/components/charts/history-state";
import { countryOf } from "@/components/fleet";
import { Section, SectionHeader, SectionTitle } from "@/components/page";
import { Button } from "@/components/ui/button";
import { LivePill, type LiveTone } from "@/components/ui/live-pill";
import { ApiError, isStatus } from "@/lib/api/client";
import { queries } from "@/lib/api/queries";
import type { components } from "@/lib/api/schema";
import { MAX_ROWS } from "@/lib/logs/tail";
import { clockSeconds } from "@/lib/time";
import { shortId } from "@/lib/uuid";
import { type Class, classOf, type Request } from "./requests";
import { RequestsTable } from "./requests-table";
import { RequestsToolbar } from "./requests-toolbar";
import { useRequests } from "./use-requests";

type LogView = components["schemas"]["LogView"];

// A 422's own sentence, when the stored requests can't be read.
const problemOf = (error: unknown): string | null => {
  return isStatus(error, 422) && error instanceof ApiError
    ? error.message
    : null;
};

// Requests: one list, newest first. Each request the proxy serves streams in
// at the top as it happens; the requests ClickHouse keeps page in below,
// back to the oldest it keeps. A request shows once, whichever way it came,
// and a forwarded one shows as the node that served it.
export const RequestsView = ({
  view,
  error,
  onRetry,
  names
}: {
  // The live stream's grant and sources; undefined while it loads.
  view: LogView | undefined;
  // Why reading the stream's grant failed, and asking again.
  error?: unknown;
  onRetry?: () => void;
  // Service names by id, to say "web" for the proxy's "svc-<id>-web".
  names: ReadonlyMap<string, string>;
}) => {
  const { rows, first, refused, tail } = useRequests({ view });
  const live = tail.status;
  // When Pause was pressed, for the pill.
  const [paused, setPaused] = useState<number | null>(null);
  const pause = () => {
    setPaused(Date.now());
    tail.pause();
  };
  const resume = () => {
    setPaused(null);
    tail.resume();
  };
  const [only, setOnly] = useState<Class>("all");
  const [query, setQuery] = useState("");
  // Typing stays quick: the table catches up with the filter after it.
  const needle = useDeferredValue(query).trim().toLowerCase();

  // How many of each class.
  const counts = useMemo(() => {
    const counts = new Map<Class, number>();
    for (const r of rows) {
      const c = classOf(r.status);
      counts.set(c, (counts.get(c) ?? 0) + 1);
    }
    return counts;
  }, [rows]);
  const shown = useMemo(
    () =>
      rows.filter(
        (r) =>
          (only === "all" || classOf(r.status) === only) &&
          (needle === "" || `${r.host}${r.path}`.toLowerCase().includes(needle))
      ),
    [rows, only, needle]
  );

  const n = view?.sources.length ?? 0;
  const failed = !view && error != null;
  const tone: LiveTone = failed
    ? "stopped"
    : paused != null || !view
      ? "quiet"
      : n === 0
        ? "stopped"
        : live === "connected"
          ? "live"
          : live === "connecting"
            ? "quiet"
            : "stopped";
  const said = failed
    ? `Not streaming: ${error instanceof Error ? error.message : "Meridian couldn't start it"}`
    : !view
      ? "Connecting…"
      : n === 0
        ? "No proxy reported"
        : paused != null
          ? `Paused at ${clockSeconds(paused)} UTC`
          : live === "connected"
            ? "Streaming"
            : live === "connecting"
              ? "Connecting…"
              : live === "rejected"
                ? "Stopped: reload the page to keep reading"
                : "Not streaming";

  const code = historyCode(first.error);
  const problem = problemOf(first.error);

  const nameOf = useCallback(
    (r: Request) => {
      const name = r.serviceId != null ? names.get(r.serviceId) : undefined;
      // A service this page has no name for is shown by its id, short.
      if (name != null) return name;
      return r.serviceId != null
        ? `service #${shortId(r.serviceId)}`
        : r.service;
    },
    [names]
  );

  // Each server's country by its name, for the flag beside Served by.
  const servers = useQuery(queries.servers());
  const countries = useMemo(
    () =>
      new Map(
        (servers.data?.servers ?? []).map(
          (s) => [s.name, countryOf(s)] as const
        )
      ),
    [servers.data]
  );
  const serverCountry = useCallback(
    (server: string) => countries.get(server) ?? "",
    [countries]
  );

  return (
    <Section aria-labelledby="traffic-requests">
      <SectionHeader>
        <SectionTitle id="traffic-requests">Requests</SectionTitle>
        <LivePill tone={tone}>{said}</LivePill>
        {failed && onRetry && (
          <Button type="button" size="small" onClick={onRetry}>
            Try again
          </Button>
        )}
        <span className="ms-auto text-xs text-ink-muted">
          newest first · live, then stored
        </span>
      </SectionHeader>
      <RequestsToolbar
        only={only}
        onOnly={setOnly}
        total={rows.length}
        counts={counts}
        query={query}
        onQuery={setQuery}
        paused={paused != null}
        canPause={!!view && n > 0}
        onPause={pause}
        onResume={resume}
      />
      {refused.size > 0 && (
        <p className="text-xs text-ink-faint">
          Not streaming from {[...refused].join(", ")}: its agent refused to
          send the proxy&apos;s lines.
        </p>
      )}
      {code && (
        <p className="text-xs text-ink-faint">
          Stored requests aren&apos;t available: ClickHouse isn&apos;t
          answering. Live requests still show.
        </p>
      )}
      {tail.cut && (
        <p className="text-xs text-ink-faint">
          Holding the newest {formatValue(MAX_ROWS, "count")} requests: older
          ones were let go to keep the page light.
        </p>
      )}
      <RequestsTable
        shown={shown}
        any={rows.length > 0}
        nameOf={nameOf}
        countryOf={serverCountry}
        loading={first.isPending}
        older={{
          more: tail.more,
          cut: tail.cut,
          state: tail.olderState,
          load: () => void tail.loadOlder()
        }}
        failed={first.error != null && code === null && problem === null}
        problem={problem}
      />
    </Section>
  );
};
