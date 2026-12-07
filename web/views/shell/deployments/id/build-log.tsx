import { useQueryClient } from "@tanstack/react-query";
import { useCallback, useEffect, useMemo, useRef, useState } from "react";
import { Icon } from "@/components/icon";
import type { Deployment } from "@/components/service/deployment";
import { Button } from "@/components/ui/button";
import { Card, CardHeader } from "@/components/ui/card";
import { LivePill } from "@/components/ui/live-pill";
import { Rows, useVirtualRows } from "@/components/ui/virtual";
import { queries } from "@/lib/api/queries";
import { pluralize } from "@/lib/text";
import { useCopy } from "@/lib/use-copy";
import { useLive } from "@/lib/use-live";

const MAX_LIVE = 1 << 20; // characters a build's live log keeps, as Meridian keeps 1 MB
const NEAR_END = 24; // px from the end that still counts as the end
const ROW = 20; // px a line takes before it is measured
const lineCount = (text: string) =>
  text ? text.split("\n").filter(Boolean).length : 0;

// A build's log: what Meridian kept, its last 1 MB, live while it builds.
export const BuildLog = ({
  d,
  log,
  truncated,
  building
}: {
  d: Deployment;
  log: string;
  // Meridian kept only the log's last 1 MB.
  truncated: boolean;
  building: boolean;
}) => {
  // The text the live view shows, as it last said; Meridian's own log
  // otherwise. Copy and the count read the same text as the view, so they
  // never lag behind it.
  const [live, setLive] = useState<string | null>(null);
  const shown = building && live !== null ? live : log;
  const report = useCallback((text: string) => setLive(text), []);
  const cut = !building && truncated;
  const { copied, copy } = useCopy();
  return (
    <Card as="section" aria-labelledby="h-build-log">
      <CardHeader id="h-build-log" title="Build log">
        <span className="inline-flex items-center gap-2">
          <span className="text-xs font-normal text-ink-muted">
            {cut ? "cut to its last 1 MB" : pluralize(lineCount(shown), "line")}
          </span>
          <Button
            type="button"
            variant="plain"
            size="small"
            onClick={() => void copy(shown)}
            disabled={!shown}
          >
            <Icon name={copied ? "copied" : "copy"} />
            {copied ? "Copied" : "Copy log"}
          </Button>
          <span role="status" className="sr-only">
            {copied ? "Copied" : ""}
          </span>
        </span>
      </CardHeader>
      <div className="p-4">
        {building ? (
          <LiveLog deploymentId={d.id} log={log} onText={report} />
        ) : (
          <div className="flex flex-col gap-2">
            {cut && (
              <p className="text-xs text-ink-muted">
                This log was longer than 1 MB: Meridian kept its end, below.
              </p>
            )}
            <Log text={log} />
          </div>
        )}
      </div>
    </Card>
  );
};

// The end of text past MAX_LIVE characters let go, at a line's start.
const keepEnd = (text: string): { text: string; trimmed: boolean } => {
  if (text.length <= MAX_LIVE) return { text, trimmed: false };
  const keep = text.slice(-MAX_LIVE);
  const line = keep.indexOf("\n");
  return { text: line >= 0 ? keep.slice(line + 1) : keep, trimmed: true };
};

// How much of a chunk's start text already ends with: what was received
// while the stored log was read again, and is in it already.
const overlap = (text: string, chunks: readonly string[]): number => {
  for (let n = chunks.length; n > 0; n--)
    if (text.endsWith(chunks.slice(0, n).join(""))) return n;
  return 0;
};

const LiveLog = ({
  deploymentId,
  log,
  onText
}: {
  deploymentId: string;
  log: string;
  onText: (text: string) => void;
}) => {
  // The text as it was when the stream opened; a refresh of the page
  // mustn't add it twice.
  const [start] = useState(log);
  // The whole text so far, its start let go past MAX_LIVE characters (at
  // a line's start), and whether that happened.
  const [built, setBuilt] = useState({ text: start, trimmed: false });
  // A build stream sends no backlog: what was logged while it was down (or
  // before it opened) is read from Meridian's copy on each connect. Chunks
  // that come meanwhile wait here, so the read doesn't drop or repeat them.
  const client = useQueryClient();
  const reading = useRef<string[] | null>(null);
  // A reconnect while a read is out: that read may predate the drop, so
  // another follows it.
  const again = useRef(false);
  const readKept = () => {
    const chunks: string[] = [];
    reading.current = chunks;
    again.current = false;
    client
      .fetchQuery({ ...queries.buildLog(deploymentId), staleTime: 0 })
      .then(
        (read) => {
          const rest = chunks.slice(overlap(read.log, chunks)).join("");
          setBuilt((was) => {
            const next = keepEnd(read.log + rest);
            return {
              text: next.text,
              trimmed: was.trimmed || read.truncated || next.trimmed
            };
          });
        },
        () => {
          // Meridian's copy couldn't be read: the stream carries on.
          setBuilt((was) => {
            const next = keepEnd(was.text + chunks.join(""));
            return { text: next.text, trimmed: was.trimmed || next.trimmed };
          });
        }
      )
      .finally(() => {
        if (reading.current !== chunks) return;
        reading.current = null;
        if (again.current) readKept();
      });
  };
  const status = useLive(
    { stream: "build", deployment_id: deploymentId },
    (data, type) => {
      if (type !== "build" || typeof data !== "string") return;
      if (reading.current) {
        reading.current.push(data);
        return;
      }
      setBuilt((was) => {
        const next = keepEnd(was.text + data);
        return { text: next.text, trimmed: was.trimmed || next.trimmed };
      });
    },
    (changed) => {
      if (changed !== "connected") return;
      if (reading.current) again.current = true;
      else readKept();
    }
  );
  const { text, trimmed } = built;
  useEffect(() => onText(text), [text, onText]);
  return (
    <div className="flex flex-col gap-2">
      <div>
        {status === "connected" ? (
          <LivePill tone="live">Live</LivePill>
        ) : status === "rejected" ? (
          <LivePill tone="stopped">Stopped: reload to try again</LivePill>
        ) : (
          <LivePill tone="quiet">Connecting…</LivePill>
        )}
      </div>
      {trimmed && (
        <p className="text-xs text-ink-muted">
          The start of this log was let go: the page keeps its last 1 MB while
          it builds, as Meridian does.
        </p>
      )}
      <Log text={text} follow />
    </div>
  );
};

// The whole log as text, a line at a time, only the lines in view drawn: a
// log region screen readers don't read out line by line (it would never
// stop while a build runs), that takes focus so the keyboard can scroll it.
// Following, it opens at its end and stays there as text comes, unless the
// reader scrolled up to read.
const Log = ({ text, follow = false }: { text: string; follow?: boolean }) => {
  const scroller = useRef<HTMLDivElement>(null);
  const lines = useMemo(() => {
    const all = text.split("\n");
    if (all.at(-1) === "") all.pop();
    return all;
  }, [text]);
  const [atEnd, setAtEnd] = useState(true);
  const list = useVirtualRows({
    rows: lines,
    keyOf: (_, i) => i,
    scroller,
    estimate: ROW,
    newest: "end",
    follow: follow && atEnd
  });
  if (!text)
    return <p className="text-sm text-ink-muted">Nothing logged yet.</p>;
  return (
    <div
      ref={scroller}
      role="log"
      aria-label="Build log"
      aria-live="off"
      // biome-ignore lint/a11y/noNoninteractiveTabindex: a scrolling log must take focus so the keyboard can scroll it
      tabIndex={0}
      className="max-h-[36rem] overflow-auto rounded-card border border-line bg-surface py-2 font-mono text-xs/5 [overflow-anchor:none]"
      onScroll={(e) => {
        const el = e.currentTarget;
        setAtEnd(el.scrollHeight - el.scrollTop - el.clientHeight < NEAR_END);
      }}
    >
      <Rows list={list}>
        {list.items.map((item) => (
          <div
            key={item.key}
            ref={list.measure}
            data-index={item.index}
            className="min-h-5 px-3.5 wrap-anywhere whitespace-pre-wrap"
          >
            {lines[item.index]}
          </div>
        ))}
      </Rows>
    </div>
  );
};
