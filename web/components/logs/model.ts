// The lines a stored-then-live viewer holds: the newest stored rows from
// ClickHouse (runQuery), older pages as the reader scrolls up, then the live
// lines from /live. Kept apart from the page; log-stream.tsx draws it.
//
// A live line that repeats a stored row is shown once. They are matched on
// server, container (when the view names it), timestamp and text, one live
// line to one stored row, so two replicas' identical lines both stay.
// The rows held are a window of at most MAX_ROWS: the end away from where
// the reader is gives way (see trimOldest and trimNewest).
import { PLAIN, parseAnsi, type Segment } from "@/lib/logs/ansi";
import type { Batch, Notice } from "@/lib/logs/book";
import { lowerOf } from "@/lib/logs/highlight";
import { parseStructured } from "@/lib/logs/structured";
import { isLevel, type Level, levelOf } from "./levels";

export const MAX_ROWS = 10_000; // rows held in the page
const MAX_REPEATS = 20_000; // identities of dropped repeats remembered

type SourceInfo = {
  id: number;
  label: string;
  server: string;
  title: string;
  tone: number;
  // The container's full id (LogSource.container_id); empty when unknown.
  container_id?: string;
};

// Where a row comes from: a container the live view streams, or a server
// only stored rows name (a container that is gone).
type Origin = {
  key: string;
  label: string;
  title: string;
  server: string;
  tone: number;
  live: boolean;
  // The container's short id, as stored rows name it (their replica).
  replica?: string;
};

export type Row = {
  id: number;
  // A stored row's id: also the cursor for the rows older than it.
  cursor?: string;
  key: number; // ms since the epoch, with the digits below a ms as a fraction
  ts: string; // the timestamp as it came
  origin: Origin;
  stream?: "out" | "err";
  level: Level;
  stored: boolean;
  segments: readonly Segment[];
  // A JSON line: its fields, to open under it.
  fields?: [string, string][];
  hidden?: string;
  notice?: Notice;
  // A notice about every source, not its origin alone.
  all?: boolean;
  lower: string;
  // The repeat check's keys for it, let go when it is trimmed: the key it
  // shares with its twin (while unmatched), and a live line's own.
  match?: string;
  live?: string;
  // The repeat its twin left when it was dropped for this row, let go with
  // it so the twin can be read again.
  twin?: string;
};

// A stored logs row, as runQuery answers it.
type StoredRow = Record<string, unknown>;

// FNV-1a over the text: the repeat check keeps this, not the line.
const hash = (text: string): string => {
  let h = 0x811c9dc5;
  for (let i = 0; i < text.length; i++) {
    h ^= text.charCodeAt(i);
    h = Math.imul(h, 0x01000193);
  }
  return (h >>> 0).toString(36);
};

// A line's identity past its source: exact time, length and hash.
const body = (exact: string, message: string) =>
  `${exact}|${message.length}|${hash(message)}`;

const TIMESTAMP =
  /^(\d{4}-\d\d-\d\dT\d\d:\d\d:\d\d)(?:\.(\d+))?(Z|[+-]\d\d:\d\d)$/;

// stamp reads an RFC 3339 timestamp with up to nine fraction digits: the
// sortable key (ms) and an exact text for the repeat check, the same for
// "…:27.28Z" and "…:27.280000000Z".
export const stamp = (text: string): { key: number; exact: string } | null => {
  const match = TIMESTAMP.exec(text);
  if (!match) return null;
  const whole = Date.parse(`${match[1]}${match[3]}`);
  if (Number.isNaN(whole)) return null;
  const fraction = (match[2] ?? "").slice(0, 9).padEnd(9, "0");
  return {
    key: whole + Number(`0.${fraction}`) * 1000,
    exact: `${whole / 1000}.${fraction}`
  };
};

const two = (n: number) => String(n).padStart(2, "0");

// utcClock is HH:MM:SS.mmm in UTC, as the charts beside the lines are.
export const utcClock = (ms: number): string => {
  const d = new Date(ms);
  return `${two(d.getUTCHours())}:${two(d.getUTCMinutes())}:${two(d.getUTCSeconds())}.${String(d.getUTCMilliseconds()).padStart(3, "0")}`;
};

// fieldsOf is a JSON line's fields, nested keys joined with "." the way
// stored attributes are, or undefined for any other line.
const fieldsOf = (message: string): [string, string][] | undefined => {
  const text = message.trim();
  if (!text.startsWith("{") || !text.endsWith("}")) return undefined;
  let parsed: unknown;
  try {
    parsed = JSON.parse(text);
  } catch {
    return undefined;
  }
  if (!parsed || typeof parsed !== "object" || Array.isArray(parsed))
    return undefined;
  const out: [string, string][] = [];
  const walk = (prefix: string, object: Record<string, unknown>) => {
    for (const [key, value] of Object.entries(object)) {
      if (value && typeof value === "object" && !Array.isArray(value)) {
        walk(`${prefix}${key}.`, value as Record<string, unknown>);
      } else {
        out.push([
          prefix + key,
          typeof value === "string" ? value : JSON.stringify(value)
        ]);
      }
    }
  };
  walk("", parsed as Record<string, unknown>);
  return out;
};

const plural = (count: number, word: string) =>
  `${count.toLocaleString("en-US")} ${word}${count === 1 ? "" : "s"}`;

export class Ledger {
  rows: Row[] = [];
  readonly origins = new Map<string, Origin>();
  // Lines not held because the window gave way at its newest end: the
  // reader is back in older pages, or a catch-up couldn't reach the lines
  // held (newerMore: then there are more than counted). Jumping to the
  // newest starts over.
  newerCut = 0;
  newerMore = false;
  // Rows let go at the oldest end; their stored part can be read again.
  olderCut = 0;
  // By track (see trackOf): the time (ms) of the newest line held, stored
  // or live. A catch-up reads on from these.
  readonly newestBy = new Map<string, number>();
  private readonly byId = new Map<number, Origin>();
  private readonly byServer = new Map<string, Origin>();
  private readonly byReplica = new Map<string, Origin>();
  private readonly state = new Map<
    number,
    { off: boolean; refused: string | false; ended: boolean }
  >();
  private readonly targets: Record<string, string>;
  // Whether every live source names its container, so a match can.
  private readonly exact: boolean;
  // The stored rows held, by cursor, and the live lines, by source.
  private readonly ids = new Set<string>();
  private readonly lives = new Set<string>();
  // Rows of each side that no line of the other side has matched yet.
  private readonly storedOpen = new Map<string, Row[]>();
  private readonly liveOpen = new Map<string, Row[]>();
  // Identities seen but held by no row (a repeat that was dropped).
  private readonly repeats = new Set<string>();
  private nextId = 1;
  private nextTone: number;

  constructor(sources: SourceInfo[], targets: Record<string, string>) {
    this.targets = targets;
    this.exact =
      sources.length > 0 && sources.every((s) => Boolean(s.container_id));
    for (const s of sources) {
      const origin: Origin = {
        key: `live:${s.id}`,
        label: s.label,
        title: s.title,
        server: s.server,
        tone: s.tone,
        live: true,
        replica: s.container_id?.slice(0, 12)
      };
      this.origins.set(origin.key, origin);
      this.byId.set(s.id, origin);
      if (!this.byServer.has(s.server)) this.byServer.set(s.server, origin);
      if (origin.replica) this.byReplica.set(origin.replica, origin);
      this.state.set(s.id, { off: false, refused: false, ended: false });
    }
    this.nextTone = sources.length;
  }

  has(sourceId: number): boolean {
    return this.byId.has(sourceId);
  }

  // What a catch-up keeps its marks by: the container when every live
  // source names its own (a container's rows land in time order; two
  // containers' on one server needn't), else the server.
  trackOf(server: string, replica?: string): string {
    return this.exact && replica ? `${server}|${replica}` : server;
  }

  // The key a live line and a stored row share when they are one line.
  private matchKey(server: string, replica: string | undefined, b: string) {
    return this.exact ? `${server}|${replica ?? ""}|${b}` : `${server}|${b}`;
  }

  // The origin of a stored row: its live container, else the live one on
  // its server, else one for the server alone.
  private storedOrigin(server: string, replica: string): Origin {
    const own = this.exact ? this.byReplica.get(replica) : undefined;
    if (own) return own;
    const known = this.byServer.get(server);
    if (known) return known;
    const origin: Origin = {
      key: `stored:${server}`,
      label: server,
      title: `${server}: stored lines only, no container there streams now`,
      server,
      tone: this.nextTone++ % 8,
      live: false
    };
    this.origins.set(origin.key, origin);
    this.byServer.set(server, origin);
    return origin;
  }

  private remember(identity: string) {
    this.repeats.add(identity);
    if (this.repeats.size > MAX_REPEATS) {
      const oldest = this.repeats.values().next().value;
      if (oldest !== undefined) this.repeats.delete(oldest);
    }
  }

  // Takes a page of stored rows (newest first, as runQuery answers). older
  // says it is a page from before every row held; otherwise it is the first
  // page or a catch-up after it. Returns the rows it added.
  addStored(page: StoredRow[], older: boolean): number {
    if (!older && this.newerCut > 0) return 0;
    const fresh: Row[] = [];
    // The newest row added of each track: a row's own container, which
    // its origin isn't when that container is gone.
    const marks = new Map<string, number>();
    for (let i = page.length - 1; i >= 0; i--) {
      const raw = page[i];
      if (!raw) continue;
      const ts = typeof raw.ts === "string" ? raw.ts : "";
      const at = stamp(ts);
      if (!at) continue;
      const cursor = typeof raw.id === "string" ? raw.id : undefined;
      if (cursor && (this.ids.has(cursor) || this.repeats.has(`s:${cursor}`)))
        continue;
      const server = typeof raw.server === "string" ? raw.server : "";
      const replica = typeof raw.replica === "string" ? raw.replica : "";
      const message = typeof raw.message === "string" ? raw.message : "";
      const match = this.matchKey(server, replica, body(at.exact, message));
      // Shown live already: that line stands for it.
      const twin = this.liveOpen.get(match)?.shift();
      if (twin) {
        if (!this.liveOpen.get(match)?.length) this.liveOpen.delete(match);
        twin.match = undefined;
        if (cursor) {
          twin.twin = `s:${cursor}`;
          this.remember(twin.twin);
        }
        continue;
      }
      const stream = raw.stream === "stderr" ? "err" : "out";
      const row = this.line({
        cursor,
        origin: this.storedOrigin(server, replica),
        ts,
        key: at.key,
        stream,
        level: isLevel(raw.level) ? raw.level : levelOf(message, stream),
        stored: true,
        message
      });
      row.match = match;
      this.open(this.storedOpen, match, row);
      if (cursor) this.ids.add(cursor);
      fresh.push(row);
      const track = this.trackOf(server, replica);
      if (at.key > (marks.get(track) ?? -Infinity)) marks.set(track, at.key);
    }
    if (older) {
      // A page read up to a time, not a cursor, can hold rows of the
      // oldest row's second that are newer than it: those go in by time.
      const first = this.rows[0]?.key ?? Infinity;
      const before = fresh.filter((row) => row.key <= first);
      for (const row of fresh) if (row.key > first) this.insert(row);
      this.rows = [...before, ...this.rows];
    } else for (const row of fresh) this.insert(row);
    for (const [track, key] of marks)
      if (key > (this.newestBy.get(track) ?? -Infinity))
        this.newestBy.set(track, key);
    return fresh.length;
  }

  // Takes one live batch. Returns the rows it added, and whether it says
  // the agents are still there (lines, a drop or an end).
  apply(batch: Batch): { added: Row[]; active: boolean } {
    const origin = this.byId.get(batch.source);
    const state = this.state.get(batch.source);
    if (!origin || !state) return { added: [], active: false };
    const cut = this.newerCut > 0;
    const added: Row[] = [];
    const add = (row: Row) => {
      if (cut) return;
      this.insert(row);
      added.push(row);
    };

    if (batch.off && !state.off) {
      state.off = true;
      add(
        this.notice(
          origin,
          "off",
          `Logs are off on ${origin.server}'s agent. Set MERIDIAN_LOGS=1 there to turn them on.`
        )
      );
    }
    if (batch.refused && state.refused !== batch.refused) {
      state.refused = batch.refused;
      add(this.notice(origin, "refused", `Logs refused: ${batch.refused}`));
    }

    const lines: Row[] = [];
    let arrived = false;
    for (const raw of batch.lines ?? []) {
      const at = stamp(raw.t);
      const b = body(at?.exact ?? raw.t, raw.m);
      const live = `${batch.source}|${b}`;
      if (this.lives.has(live) || this.repeats.has(`l:${live}`)) continue;
      arrived = true;
      const match = this.matchKey(origin.server, origin.replica, b);
      // Stored already: that row stands for it.
      const twin = this.storedOpen.get(match)?.shift();
      if (twin) {
        if (!this.storedOpen.get(match)?.length) this.storedOpen.delete(match);
        twin.match = undefined;
        twin.twin = `l:${live}`;
        this.remember(twin.twin);
        continue;
      }
      if (cut) {
        this.newerCut++;
        this.remember(`l:${live}`);
        continue;
      }
      const stream = raw.s === "err" ? "err" : "out";
      const row = this.line({
        origin,
        ts: raw.t,
        key: at?.key ?? this.now(),
        stream,
        level: levelOf(raw.m, stream),
        stored: false,
        message: raw.m
      });
      row.match = match;
      row.live = live;
      this.lives.add(live);
      this.open(this.liveOpen, match, row);
      lines.push(row);
    }
    const active = arrived || !!batch.dropped || !!batch.ended;
    if (arrived)
      Object.assign(state, { off: false, refused: false, ended: false });

    if (batch.dropped)
      add(
        this.notice(
          origin,
          "dropped",
          `${plural(batch.dropped, "line")} skipped: logged faster than the agent sends`,
          lines[0]?.key
        )
      );
    for (const line of lines) add(line);
    if (batch.ended && !state.ended) {
      state.ended = true;
      add(this.notice(origin, "ended", "Container stopped", lines.at(-1)?.key));
    }
    return { added, active };
  }

  // The reader is at the newest end: the oldest rows past MAX_ROWS go.
  // Returns whether a stored one went, so older pages can be read again.
  trimOldest(): boolean {
    const excess = this.rows.length - MAX_ROWS;
    if (excess <= 0) return false;
    const gone = this.rows.slice(0, excess);
    this.rows = this.rows.slice(excess);
    for (const row of gone) this.release(row);
    this.olderCut += gone.filter((row) => !row.notice).length;
    return gone.some((row) => row.stored);
  }

  // The reader is back in older pages: the newest rows past MAX_ROWS go,
  // and live lines are counted instead of held until the reader jumps to
  // the newest (which starts over).
  trimNewest(): number {
    const excess = this.rows.length - MAX_ROWS;
    if (excess <= 0) return 0;
    const gone = this.rows.slice(MAX_ROWS);
    this.rows = this.rows.slice(0, MAX_ROWS);
    for (const row of gone) this.release(row);
    const count = gone.filter((row) => !row.notice).length;
    this.newerCut += count;
    return count;
  }

  private open(map: Map<string, Row[]>, key: string, row: Row) {
    const list = map.get(key);
    if (list) list.push(row);
    else map.set(key, [row]);
  }

  private release(row: Row) {
    if (row.twin) this.repeats.delete(row.twin);
    if (row.cursor) this.ids.delete(row.cursor);
    if (row.live) this.lives.delete(row.live);
    if (row.match) {
      const map = row.stored ? this.storedOpen : this.liveOpen;
      const list = map.get(row.match);
      const at = list?.indexOf(row) ?? -1;
      if (list && at >= 0) {
        list.splice(at, 1);
        if (!list.length) map.delete(row.match);
      }
    }
  }

  // Where the stored rows older than every row held begin: the oldest
  // row's time (Unix seconds, rows before it), and its cursor when it is
  // stored. The time alone pages back after every stored row was let go.
  olderBound(): { before?: string; to: number } | null {
    const oldest = this.rows.find((row) => !row.notice);
    if (!oldest) return null;
    return { before: oldest.cursor, to: Math.floor(oldest.key / 1000) + 1 };
  }

  // A stretch a catch-up couldn't read, said where it is: just before the
  // oldest row it did read (at), so the stored rows above and below it
  // stay as they are. It belongs to one container's lines (replica, when
  // sources name theirs) or server's, or with no server to every source's:
  // then no container's chip is on it or hides it.
  gap(at: number, text: string, server?: string, replica?: string) {
    const origin = server
      ? ((this.exact && replica ? this.byReplica.get(replica) : undefined) ??
        this.byServer.get(server))
      : this.origins.values().next().value;
    if (!origin || this.newerCut > 0) return;
    const row = this.notice(origin, "dropped", text, at - 0.001);
    if (!server) row.all = true;
    this.insert(row);
  }

  // A catch-up that couldn't reach the lines held: what it read isn't
  // shown, and live lines are counted from here, until the reader jumps
  // to the newest.
  cutNewer(count: number) {
    this.newerCut += Math.max(count, 1);
    this.newerMore = true;
  }

  // Whether every live source has said it won't stream.
  unavailable(): boolean {
    const all = [...this.state.values()];
    return all.length > 0 && all.every((s) => s.off || s.refused);
  }

  private line(fields: {
    cursor?: string;
    origin: Origin;
    ts: string;
    key: number;
    stream: "out" | "err";
    level: Level;
    stored: boolean;
    message: string;
  }): Row {
    const { message, ...rest } = fields;
    const structured = parseStructured(message, this.targets);
    return this.record({
      ...rest,
      segments: structured?.segments ?? parseAnsi(message),
      hidden: structured?.hidden,
      fields: structured ? fieldsOf(message) : undefined
    });
  }

  private notice(
    origin: Origin,
    notice: Notice,
    text: string,
    key = this.now()
  ): Row {
    return this.record({
      notice,
      origin,
      ts: "",
      key,
      level: notice === "off" || notice === "refused" ? "warn" : "info",
      stored: false,
      segments: [{ text, classes: PLAIN }]
    });
  }

  // Arrival time, but never before the newest row: what the viewer says
  // goes at the end.
  private now(): number {
    return Math.max(Date.now(), this.rows.at(-1)?.key ?? 0);
  }

  private record(fields: Omit<Row, "id" | "lower">): Row {
    const plain = fields.segments.map((segment) => segment.text).join("");
    const lower = lowerOf(fields.hidden ? `${plain}\n${fields.hidden}` : plain);
    return { ...fields, id: this.nextId++, lower };
  }

  // Into its place by timestamp, searching from the end.
  private insert(row: Row) {
    if (!row.notice && !row.stored) {
      const track = this.trackOf(row.origin.server, row.origin.replica);
      if (row.key > (this.newestBy.get(track) ?? -Infinity))
        this.newestBy.set(track, row.key);
    }
    let index = this.rows.length;
    while (index > 0) {
      const before = this.rows[index - 1];
      if (before === undefined || !(before.key > row.key)) break;
      index--;
    }
    this.rows.splice(index, 0, row);
  }
}

export type Filter = {
  query: string; // lower-cased
  level: "all" | "error" | "warn";
  stream: "both" | "out" | "err";
  hidden: ReadonlySet<string>; // origin keys switched off
};

export const matches = (row: Row, filter: Filter): boolean => {
  if (!row.all && filter.hidden.has(row.origin.key)) return false;
  if (filter.level !== "all" && row.level !== filter.level && !row.notice)
    return false;
  if (filter.stream !== "both" && row.stream && row.stream !== filter.stream)
    return false;
  return !filter.query || row.lower.includes(filter.query);
};
