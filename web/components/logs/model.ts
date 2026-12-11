import type { LogSource } from "@/lib/api/types";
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
import { type Level, levelOf } from "./levels";

export type Origin = {
  key: string;
  label: string;
  title: string;
  // Unset for a server's stored lines.
  name?: string;
  server: string;
  tone: number;
};

export type Row = {
  // A live line and its stored copy share it.
  id: string;
  cursor?: string;
  key: number; // ms since the epoch, sub-ms digits as a fraction
  ts: string;
  origin: Origin;
  stream?: "out" | "err";
  level: Level;
  stored: boolean;
  segments: readonly Segment[];
  fields?: [string, string][];
  hidden?: string;
  notice?: Notice;
  lower: string;
};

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

const originsOf = (sources: readonly LogSource[]) => {
  const origins = new Map<string, Origin>();
  const byId = new Map<string, Origin>();
  const byReplica = new Map<string, Origin>();
  const byServer = new Map<string, Origin>();
  for (const s of sources) {
    const origin: Origin = {
      key: `live:${s.id}`,
      label: s.label,
      title: `${s.name} on ${s.server}`,
      name: s.name,
      server: s.server,
      tone: s.tone
    };
    origins.set(origin.key, origin);
    byId.set(s.id, origin);
    byReplica.set(s.container_id.slice(0, 12), origin);
    if (!byServer.has(s.server)) byServer.set(s.server, origin);
  }
  return { origins, byId, byReplica, byServer };
};

const record = (fields: Omit<Row, "lower">): Row => {
  const plain = fields.segments.map((segment) => segment.text).join("");
  const lower = lowerOf(fields.hidden ? `${plain}\n${fields.hidden}` : plain);
  return { ...fields, lower };
};

type LineFields = {
  id: string;
  cursor?: string;
  origin: Origin;
  ts: string;
  key: number;
  stream: "out" | "err";
  level?: Level;
  stored: boolean;
  message: string;
};

// One stored log row as the history API returns it; null without a timestamp.
export const storedLine = (raw: Record<string, unknown>) => {
  const ts = typeof raw.ts === "string" ? raw.ts : "";
  const at = stamp(ts);
  if (!at) return null;
  const server = typeof raw.server === "string" ? raw.server : "";
  const replica = typeof raw.replica === "string" ? raw.replica : "";
  const message = typeof raw.message === "string" ? raw.message : "";
  return {
    id: `${server}|${replica}|${lineIdentity(at.exact, message)}`,
    cursor: typeof raw.id === "string" ? raw.id : undefined,
    server,
    replica,
    ts,
    key: at.key,
    stream: raw.stream === "stderr" ? ("err" as const) : ("out" as const),
    level: raw.level as Level,
    message
  };
};

const lineRow = (fields: LineFields, targets: Record<string, string>): Row => {
  const { message, level, ...rest } = fields;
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

export const rowsOf = (
  sources: readonly LogSource[],
  targets: Record<string, string>
) => {
  const { origins, byId, byReplica, byServer } = originsOf(sources);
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

  const line = (fields: LineFields): Row => lineRow(fields, targets);

  // A refusal's id is the same each time, so it shows once.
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

  const stored = (raw: Record<string, unknown>): Row | null => {
    const found = storedLine(raw);
    if (!found) return null;
    const { server, replica, ...fields } = found;
    return line({
      ...fields,
      origin: storedOrigin(server, replica),
      stored: true
    });
  };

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
  query: string;
  level: "all" | "error" | "warn";
  stream: "both" | "out" | "err";
  hidden: ReadonlySet<string>;
};

export const matches = (row: Row, filter: Filter): boolean => {
  if (filter.hidden.has(row.origin.key)) return false;
  if (filter.level !== "all" && row.level !== filter.level && !row.notice)
    return false;
  if (filter.stream !== "both" && row.stream && row.stream !== filter.stream)
    return false;
  return !filter.query || row.lower.includes(filter.query);
};
