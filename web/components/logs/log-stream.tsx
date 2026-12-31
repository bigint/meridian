import { useDeferredValue, useMemo, useState } from "react";
import type { Filters } from "@/components/explorer/filters";
import type { LogView as Log } from "@/lib/api/types";
import { usePrefs } from "@/lib/prefs";
import { ContainerChips } from "./container-chips";
import { LogPane } from "./log-pane";
import { type Filter, rowsOf } from "./model";
import { drawRows, shownNoteOf } from "./stream-counts";
import { Toolbar } from "./toolbar";
import { type HistoryMode, useStoredTail } from "./use-stored-tail";

type LogView = Pick<Log, "stream" | "grant" | "sources">;

type Counts = {
  shown: number;
  total: number;
};

const SPAN = 30 * 86_400; // the server shortens it to what it keeps

type Props = {
  view: LogView;
  // Names the app containers a proxy's request lines point at.
  targets?: Record<string, string>;
  name: string;
  history: { projectId: string; filters: Filters } | null;
  containers?: boolean;
  explorer?: string;
  chart?: React.ReactNode;
  foot: (counts: Counts, mode: HistoryMode) => React.ReactNode;
};

export const LogStream = (props: Props) => {
  // A different stream or grant starts over.
  return <Stream key={`${props.view.stream}:${props.view.grant}`} {...props} />;
};

const Stream = ({
  view,
  targets = {},
  name,
  history,
  containers = false,
  explorer,
  chart,
  foot
}: Props) => {
  const [make] = useState(() => rowsOf(view.sources, targets));
  const [range] = useState(() => {
    const to = Math.ceil(Date.now() / 1000) + 1;
    return { from: to - SPAN, to };
  });
  const [query, setQuery] = useState("");
  const level = usePrefs((p) => p.logLevel);
  const stream = usePrefs((p) => p.logStream);
  const wrap = usePrefs((p) => p.logWrap);
  const setPref = usePrefs((p) => p.setPref);
  const [hidden, setHidden] = useState<ReadonlySet<string>>(new Set());
  const [follow, setFollow] = useState(true);

  const deferredQuery = useDeferredValue(query.toLowerCase());
  const filter: Filter = useMemo(
    () => ({ query: deferredQuery, level, stream, hidden }),
    [deferredQuery, level, stream, hidden]
  );

  const { mode, tail } = useStoredTail({ view, history, make, range });
  const rows = useMemo(
    () => make.withGaps(tail.rows, tail.gaps),
    [make, tail.rows, tail.gaps]
  );

  const drawn = useMemo(() => drawRows(rows, filter), [rows, filter]);
  const { counts, stored, shown, storedShown } = drawn;
  const firstLive =
    mode === "stored" && stored > 0 ? drawn.firstLive : undefined;

  const origins = [...make.origins.values()];
  const multi = origins.length > 1;

  const toggleOrigin = (key: string) => {
    setHidden((off) => {
      const next = new Set(off);
      if (!next.delete(key)) next.add(key);
      return next;
    });
  };

  const keeps = mode === "stored" || mode === "loading";
  const shownNote = shownNoteOf({
    shown: shown.length,
    storedShown,
    keeps,
    deferredQuery,
    query
  });

  return (
    <div className="flex flex-col gap-4">
      <Toolbar
        query={query}
        onQuery={setQuery}
        level={level}
        onLevel={(next) => setPref("logLevel", next)}
        counts={counts}
        stream={stream}
        onStream={(next) => setPref("logStream", next)}
        history={history ? { keeps } : null}
        explorer={explorer}
        wrap={wrap}
        onWrap={() => setPref("logWrap", !wrap)}
        follow={follow}
        onFollow={() => setFollow(!follow)}
        live={{
          status: tail.status,
          unavailable:
            view.sources.length > 0 &&
            drawn.refused.size >= view.sources.length,
          heard: tail.heard
        }}
      />

      {history && chart}

      <div className="flex flex-col gap-2.5">
        {containers && (
          <ContainerChips
            origins={origins}
            hidden={hidden}
            onToggle={toggleOrigin}
            note={shownNote}
          />
        )}

        <LogPane
          name={name}
          mode={mode}
          tail={tail}
          shown={shown}
          stored={stored}
          firstLive={firstLive}
          deferredQuery={deferredQuery}
          multi={multi}
          wrap={wrap}
          follow={follow}
          setFollow={setFollow}
        />
        <span className="text-xs text-ink-muted">
          {foot({ shown: shown.length, total: counts.all }, mode)}
        </span>
      </div>
    </div>
  );
};
