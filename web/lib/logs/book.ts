// The lines a logs viewer holds, and what it says about its sources, kept
// apart from the page: components/logs-viewer.tsx draws them.
//
// Lines from every source are kept in timestamp order (a new one almost
// always lands at the end), at most MAX_LINES of them.
import { PLAIN, parseAnsi, type Segment } from "./ansi";
import { lowerOf } from "./highlight";
import { parseStructured } from "./structured";
import { parseTime } from "./time";

export const MAX_LINES = 5_000; // rows kept in the page; the oldest go first
const BACKLOG = 200; // lines of history a new reader asks each container for

type SourceInfo = {
  id: number;
  label: string;
  server: string;
  title: string;
  tone: number;
};

// A source and what the viewer last heard of it: logs off on its agent,
// refused (and why), its container stopped.
export type Source = SourceInfo & {
  held: Set<string>;
  off: boolean;
  refused: string | false;
  ended: boolean;
};

export type Notice = "off" | "refused" | "dropped" | "ended";

// One row. key is the timestamp (sortable); title is Docker's timestamp;
// segments are the runs drawn; for a JSON line, pretty is the whole object
// and hidden the fields left off the line; notice marks one the viewer
// wrote itself. lower is the text the filter searches.
export type LogRecord = {
  id: number;
  source: Source;
  key: number;
  stream?: string;
  title?: string;
  segments: readonly Segment[];
  pretty?: string;
  hidden?: string;
  notice?: Notice;
  lower: string;
};

export type Batch = {
  source: number;
  lines?: { t: string; s: string; m: string }[];
  backlog?: boolean;
  off?: boolean;
  refused?: string;
  dropped?: number;
  ended?: boolean;
};

const plural = (count: number, word: string) =>
  `${count.toLocaleString("en-US")} ${word}${count === 1 ? "" : "s"}`;

export class LogBook {
  lines: LogRecord[] = [];
  readonly sources: Map<number, Source>;
  private readonly targets: Record<string, string>;
  private readonly heldPerSource: number;
  private nextId = 1;

  constructor(sources: SourceInfo[], targets: Record<string, string>) {
    this.sources = new Map(
      sources.map((source) => [
        source.id,
        {
          ...source,
          held: new Set(),
          off: false,
          refused: false,
          ended: false
        }
      ])
    );
    this.targets = targets;
    // A backlog is a container's last BACKLOG lines, so each source keeps at
    // least that many, and all of them together about what the page holds.
    this.heldPerSource = Math.max(
      BACKLOG,
      Math.ceil(MAX_LINES / Math.max(this.sources.size, 1))
    );
  }

  // Takes one batch. Returns the rows it added, and whether it says the
  // agents are still there (lines, a drop or an end).
  apply(batch: Batch): { added: LogRecord[]; active: boolean } {
    const source = this.sources.get(batch.source);
    if (!source) return { added: [], active: false };
    const added: LogRecord[] = [];
    const add = (record: LogRecord) => {
      this.insert(record);
      added.push(record);
    };

    if (batch.off && !source.off) {
      source.off = true;
      add(
        this.notice(
          source,
          "off",
          `Logs are off on ${source.server}'s agent. Set MERIDIAN_LOGS=1 there to turn them on.`
        )
      );
    }
    if (batch.refused && source.refused !== batch.refused) {
      source.refused = batch.refused;
      add(this.notice(source, "refused", `Logs refused: ${batch.refused}`));
    }

    const lines = this.accept(source, batch);
    const active = lines.length > 0 || !!batch.dropped || !!batch.ended;
    if (lines.length)
      Object.assign(source, { off: false, refused: false, ended: false });

    if (batch.dropped)
      add(
        this.notice(
          source,
          "dropped",
          `${plural(batch.dropped, "line")} skipped: logged faster than the agent sends`,
          lines[0]?.key
        )
      );
    for (const line of lines) add(line);
    if (batch.ended && !source.ended) {
      source.ended = true;
      add(this.notice(source, "ended", "Container stopped", lines.at(-1)?.key));
    }
    return { added, active };
  }

  // Drops the oldest rows past MAX_LINES.
  trim() {
    const excess = this.lines.length - MAX_LINES;
    if (excess > 0) this.lines = this.lines.slice(excess);
  }

  clear() {
    this.lines = [];
    for (const source of this.sources.values())
      Object.assign(source, { off: false, refused: false, ended: false });
  }

  // Whether every source has said it won't stream.
  unavailable(): boolean {
    return [...this.sources.values()].every((s) => s.off || s.refused);
  }

  // The batch's lines as records. A backlog is history: it can arrive after
  // live lines (the container was already being followed) or twice (another
  // reader asked for it too), so its lines go in by timestamp and any line
  // already held, same time, stream and text, is skipped.
  private accept(source: Source, batch: Batch): LogRecord[] {
    const records: LogRecord[] = [];
    for (const raw of batch.lines ?? []) {
      const identity = `${raw.t}\n${raw.s}\n${raw.m}`;
      if (batch.backlog && source.held.has(identity)) continue;
      this.hold(source, identity);

      const structured = parseStructured(raw.m, this.targets);
      records.push(
        this.record({
          source,
          key: parseTime(raw.t) ?? this.now(),
          stream: raw.s,
          title: raw.t,
          segments: structured?.segments ?? parseAnsi(raw.m),
          pretty: structured?.pretty,
          hidden: structured?.hidden
        })
      );
    }
    return records;
  }

  // Remembers a line for the backlog check, forgetting the oldest.
  private hold(source: Source, identity: string) {
    source.held.add(identity);
    if (source.held.size > this.heldPerSource) {
      const oldest = source.held.values().next().value;
      if (oldest !== undefined) source.held.delete(oldest);
    }
  }

  private notice(
    source: Source,
    notice: Notice,
    text: string,
    key = this.now()
  ): LogRecord {
    return this.record({
      notice,
      source,
      key,
      segments: [{ text, classes: PLAIN }]
    });
  }

  // Arrival time, but never before the newest line: what the viewer says
  // goes at the end.
  private now(): number {
    return Math.max(Date.now(), this.lines.at(-1)?.key ?? 0);
  }

  private record(fields: Omit<LogRecord, "id" | "lower">): LogRecord {
    const plain = fields.segments.map((segment) => segment.text).join("");
    // Ranges past the drawn text (in hidden fields) match the filter but
    // draw no mark.
    const lower = lowerOf(fields.hidden ? `${plain}\n${fields.hidden}` : plain);
    return { ...fields, id: this.nextId++, lower };
  }

  // Into its place by timestamp, searching from the end.
  private insert(record: LogRecord) {
    let index = this.lines.length;
    while (index > 0) {
      const before = this.lines[index - 1];
      if (before === undefined || !(before.key > record.key)) break;
      index--;
    }
    this.lines.splice(index, 0, record);
  }
}

export type Filter = {
  query: string; // lower-cased
  stream: "both" | "out" | "err";
  hidden: ReadonlySet<number>; // sources switched off
};

export function matches(record: LogRecord, filter: Filter): boolean {
  if (filter.hidden.has(record.source.id)) return false;
  if (
    filter.stream !== "both" &&
    record.stream &&
    record.stream !== filter.stream
  )
    return false;
  return !filter.query || record.lower.includes(filter.query);
}
