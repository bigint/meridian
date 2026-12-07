// The rows a logs view holds, stored or live, and the filter over them.
// lib/logs/tail.ts keeps them; log-stream.tsx draws them.
import type { components } from "@/lib/api/schema";
import { PLAIN, parseAnsi, type Segment } from "@/lib/logs/ansi";
import type { Batch, Notice } from "@/lib/logs/book";
import { lowerOf } from "@/lib/logs/highlight";
import {
  type JSONObject,
  jsonObjectOf,
  parseStructured
} from "@/lib/logs/structured";
import { lineIdentity, stamp } from "@/lib/logs/time";
import { pluralize } from "@/lib/text";
import { isLevel, type Level, levelOf } from "./levels";

type LogSource = components["schemas"]["LogSource"];

// Where a row comes from: a container the live view streams, or a server
// only stored rows name (a container that is gone).
export type Origin = {
  key: string;
  label: string;
  title: string;
  server: string;
  tone: number;
};

export type Row = {
  // Server, container and the line's identity: a live line and its stored
  // copy share it. A notice's is its own.
  id: string;
  // A stored row's id: the cursor for the rows older than it.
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
  lower: string;
};

// fieldsOf is a JSON line's fields, nested keys joined with "." the way
// stored attributes are.
const fieldsOf = (object: JSONObject): [string, string][] => {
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
  walk("", object);
  return out;
};

// rowsOf turns stored rows and live batches into rows. Its origins are one
// per live container, and one per server whose stored rows no live
// container names; they grow as such servers turn up.
export const rowsOf = (
  sources: readonly LogSource[],
  targets: Record<string, string>
) => {
  const origins = new Map<string, Origin>();
  const byId = new Map<string, Origin>();
  const byReplica = new Map<string, Origin>();
  const byServer = new Map<string, Origin>();
  for (const s of sources) {
    const origin: Origin = {
      key: `live:${s.id}`,
      label: s.label,
      title: s.title,
      server: s.server,
      tone: s.tone
    };
    origins.set(origin.key, origin);
    byId.set(s.id, origin);
    byReplica.set(s.container_id.slice(0, 12), origin);
    if (!byServer.has(s.server)) byServer.set(s.server, origin);
  }
  let notices = 0;

  const storedOrigin = (server: string, replica: string): Origin => {
    const known = byReplica.get(replica) ?? byServer.get(server);
    if (known) return known;
    const origin: Origin = {
      key: `stored:${server}`,
      label: server,
      title: `${server}: stored lines only, no container there streams now`,
      server,
      tone: origins.size % 8
    };
    origins.set(origin.key, origin);
    byServer.set(server, origin);
    return origin;
  };

  const record = (fields: Omit<Row, "lower">): Row => {
    const plain = fields.segments.map((segment) => segment.text).join("");
    const lower = lowerOf(fields.hidden ? `${plain}\n${fields.hidden}` : plain);
    return { ...fields, lower };
  };

  const line = (fields: {
    id: string;
    cursor?: string;
    origin: Origin;
    ts: string;
    key: number;
    stream: "out" | "err";
    // A stored row's own level; else it is read from the line.
    level?: Level;
    stored: boolean;
    message: string;
  }): Row => {
    const { message, level, ...rest } = fields;
    // Parsed once: the level, the look and the fields all read it.
    const object = jsonObjectOf(message);
    const structured = object && parseStructured(object, targets);
    return record({
      ...rest,
      level: level ?? levelOf(message, rest.stream, object),
      segments: structured?.segments ?? parseAnsi(message),
      hidden: structured?.hidden,
      fields: object && structured ? fieldsOf(object) : undefined
    });
  };

  // A refusal's id is the same each time the agent says it, so it shows once.
  const notice = (
    origin: Origin,
    notice: Notice,
    text: string,
    id = `notice:${notices++}`
  ): Row =>
    record({
      id,
      notice,
      origin,
      ts: "",
      key: Date.now(),
      level: notice === "refused" ? "warn" : "info",
      stored: false,
      segments: [{ text, classes: PLAIN }]
    });

  // A stored logs row, as runQuery answers it; null when it has no time.
  const stored = (raw: Record<string, unknown>): Row | null => {
    const ts = typeof raw.ts === "string" ? raw.ts : "";
    const at = stamp(ts);
    if (!at) return null;
    const server = typeof raw.server === "string" ? raw.server : "";
    const replica = typeof raw.replica === "string" ? raw.replica : "";
    const message = typeof raw.message === "string" ? raw.message : "";
    return line({
      id: `${server}|${replica}|${lineIdentity(at.exact, message)}`,
      cursor: typeof raw.id === "string" ? raw.id : undefined,
      origin: storedOrigin(server, replica),
      ts,
      key: at.key,
      stream: raw.stream === "stderr" ? "err" : "out",
      level: isLevel(raw.level) ? raw.level : undefined,
      stored: true,
      message
    });
  };

  // A live batch's rows: its lines, and a notice for a refusal, lines the
  // agent skipped, or the container stopping.
  const live = (batch: Batch): Row[] => {
    const origin = byId.get(batch.source);
    const source = sources.find((s) => s.id === batch.source);
    if (!origin || !source) return [];
    const replica = source.container_id.slice(0, 12);
    const rows: Row[] = [];
    if (batch.refused)
      rows.push(
        notice(
          origin,
          "refused",
          `Logs refused: ${batch.refused}`,
          `refused:${batch.source}:${batch.refused}`
        )
      );
    if (batch.dropped)
      rows.push(
        notice(
          origin,
          "dropped",
          `${pluralize(batch.dropped, "line")} skipped: logged faster than the agent sends`
        )
      );
    for (const raw of batch.lines ?? []) {
      const at = stamp(raw.t);
      rows.push(
        line({
          id: `${source.server}|${replica}|${lineIdentity(at?.exact ?? raw.t, raw.m)}`,
          origin,
          ts: raw.t,
          key: at?.key ?? Date.now(),
          stream: raw.s === "err" ? "err" : "out",
          stored: false,
          message: raw.m
        })
      );
    }
    if (batch.ended) rows.push(notice(origin, "ended", "Container stopped"));
    return rows;
  };

  return { origins, stored, live };
};

export type Filter = {
  query: string; // lower-cased
  level: "all" | "error" | "warn";
  stream: "both" | "out" | "err";
  hidden: ReadonlySet<string>; // origin keys switched off
};

export const matches = (row: Row, filter: Filter): boolean => {
  if (filter.hidden.has(row.origin.key)) return false;
  if (filter.level !== "all" && row.level !== filter.level && !row.notice)
    return false;
  if (filter.stream !== "both" && row.stream && row.stream !== filter.stream)
    return false;
  return !filter.query || row.lower.includes(filter.query);
};
