import { useMemo, useState } from "react";
import { explorerHref, type Filters } from "@/components/explorer/filters";
import type { Level } from "@/components/logs/levels";
import { ExplorerLink } from "@/components/logs/parts";
import { Spinner, settled } from "@/components/pending";
import type { Deployment } from "@/components/service/deployment";
import { Button } from "@/components/ui/button";
import type { LogView } from "@/lib/api/types";
import { cx } from "@/lib/cx";
import { formatNumber, pluralize } from "@/lib/text";
import { sameDay } from "@/lib/time";
import { RuntimeControls } from "./runtime-controls";
import { RuntimeLevels } from "./runtime-levels";
import { RuntimeRows } from "./runtime-rows";
import { useRuntimeLines } from "./use-runtime-lines";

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
  const { first, total, tail, from: start, to: end } = lines;
  const following = !tail.paused;
  const all = lines.lines;
  const shown = useMemo(
    () => (hide.size ? all.filter((l) => !hide.has(l.level)) : all),
    [all, hide]
  );
  const long = !sameDay(start * 1000, end * 1000);

  // Spinner until the first page answers, so the chart doesn't push the table down.
  const [ready, setReady] = useState(false);
  if (!ready && settled([first])) setReady(true);

  const actions = (
    // Kept in place, unseen, so the row doesn't shift when they show.
    <span
      className={cx(
        "ms-auto inline-flex items-center gap-1.5",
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
        href={explorerHref(service.project.id, filters, "custom", {
          from: start,
          to: end
        })}
      />
    </span>
  );

  if (!ready) return <Spinner />;
  const from = live?.sources.length
    ? `, live from ${pluralize(live.sources.length, "container")}`
    : "";
  return (
    <>
      <div className="flex flex-col gap-3 p-4">
        <RuntimeControls
          serviceName={service.name}
          lines={lines}
          live={live != null}
          following={following}
          actions={actions}
        />
        <RuntimeLevels
          first={first}
          seconds={end - start}
          hide={hide}
          setHide={setHide}
        />
      </div>
      <RuntimeRows
        shown={shown}
        long={long}
        pending={first.isPending}
        live={live != null}
        tail={tail}
        following={following}
      />
      <p className="border-t border-line px-4 py-2.5 text-xs text-ink-muted">
        {`Newest ${formatNumber(shown.length)}${total != null ? ` of ${formatNumber(total)}` : ""} lines${from}. ${days ? `Kept for ${days} days.` : ""}${tail.more ? " Scroll to the end for older lines." : ""}`}
      </p>
    </>
  );
};
