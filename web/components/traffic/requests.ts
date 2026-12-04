import type { Tone } from "@/components/ui/tone";
import type { QueryResult } from "@/lib/api/queries";
import { parseTime } from "@/lib/logs/time";

// How requests read on the Traffic page, live from the proxy's lines and stored
// from ClickHouse's http rows, in one list: newest first, each request once.

// The most rows the list holds; past it, the oldest go.
export const KEEP = 2_000;
// How far apart a forward and the row of the node that served it may be
// logged and still be one request, when Cloudflare gave no ray to match.
const PAIR_MS = 5_000;

// One request. A request for a service on another node is logged twice by
// the proxy: by the node it reached, which forwards it ("remote"), and by the
// node that served it. The list shows it once, as the node that served it,
// with the forwarding node as via. ClickHouse keeps only the served row.
export type Request = {
  id: number; // the row's key in the page
  key: string; // the same request, live or stored, has the same key
  at: number; // ms
  server: string;
  method: string;
  host: string;
  path: string;
  status: number;
  took: number; // ms
  // The proxy's name live ("svc-12-web"), the service's name stored.
  service: string;
  serviceId: number | null;
  country: string;
  ray: string;
  // Logged by a node that passed the request on, and no row of the node
  // that served it has come yet.
  forwarded: boolean;
  via?: string;
  // A stored row's id, which is also the cursor for the rows older than it.
  cursor?: string;
};

export type Incoming = Omit<Request, "id" | "key">;

export type Class = "all" | "2xx" | "3xx" | "4xx" | "5xx";
export const CLASSES: Class[] = ["all", "2xx", "3xx", "4xx", "5xx"];
export const classOf = (status: number): Class =>
  status >= 500 ? "5xx" : status >= 400 ? "4xx" : status >= 300 ? "3xx" : "2xx";

export const statusTone = (status: number): Tone => {
  if (status >= 500) return "bad";
  if (status >= 400) return "warn";
  if (status >= 300) return "mute";
  return "ok";
};

const str = (v: unknown) => (typeof v === "string" ? v : "");
const num = (v: unknown) => (typeof v === "number" ? v : 0);

// The proxy names a service "svc-<id>-…": its id.
const serviceId = (name: string) => {
  const m = /^svc-(\d+)-/.exec(name);
  return m ? Number(m[1]) : null;
};

// keyOf is what makes two rows one request: Cloudflare's ray, else the node,
// the millisecond and the request and answer.
const keyOf = (r: Incoming): string => {
  if (r.ray) return `ray:${r.ray}`;
  return `${r.server}|${Math.floor(r.at)}|${r.method}|${r.host}|${r.path}|${r.status}`;
};

// A proxy access-log line as a request; null for anything else. server is
// the node whose proxy logged it.
export const parseRequest = (
  line: { t: string; m: string },
  server: string
): Incoming | null => {
  let o: Record<string, unknown>;
  try {
    o = JSON.parse(line.m);
  } catch {
    return null;
  }
  if (!o || typeof o !== "object" || o.msg !== "Request") return null;
  const service = str(o.service);
  return {
    at: parseTime(str(o.time)) ?? parseTime(line.t) ?? Date.now(),
    server,
    method: str(o.method),
    host: str(o.host),
    path: str(o.path),
    status: num(o.status),
    took: num(o.duration) / 1e6,
    service,
    serviceId: serviceId(service),
    country: str(o.country),
    ray: str(o.cf_ray),
    forwarded: service === "remote"
  };
};

// A stored http row as a request.
export const storedRequest = (row: QueryResult["rows"][number]): Incoming => {
  const id = str(row.id);
  const sid = num(row.service_id);
  return {
    at: Date.parse(str(row.ts)) || 0,
    server: str(row.server),
    method: str(row.method),
    host: str(row.host),
    path: str(row.path),
    status: num(row.status),
    took: num(row.duration_us) / 1000,
    service: str(row.service),
    serviceId: sid > 0 ? sid : null,
    country: str(row.country),
    ray: str(row.cf_ray),
    forwarded: false,
    cursor: id || undefined
  };
};

// The same request, logged by the node that forwarded it and the one that
// served it: the same Cloudflare ray, else the same request and answer
// logged close together on two nodes.
const same = (a: Incoming, b: Request): boolean => {
  if (a.ray || b.ray) return a.ray === b.ray;
  return (
    a.server !== b.server &&
    a.method === b.method &&
    a.host === b.host &&
    a.path === b.path &&
    a.status === b.status &&
    Math.abs(a.at - b.at) < PAIR_MS
  );
};

// HH:MM:SS in UTC, as the rest of the page.
export const clock = (ms: number) => new Date(ms).toISOString().slice(11, 19);

// What merging new rows did: the list, and how many of the oldest were let
// go to keep it at KEEP.
type Merged = { rows: Request[]; dropped: number };

// mergeRequests puts new requests, live or stored, into a list kept newest
// first, each request once:
// - a row whose key the list holds is the same request and is skipped,
//   unless the held one is a lone forward, which the served row replaces;
// - a forward and the row of the node that served it become that row, with
//   the forwarding node as via; a forward whose other half hasn't come
//   shows on its own, marked forwarded.
// ids numbers new rows. Past KEEP, the oldest rows go.
export const mergeRequests = (
  list: Request[],
  incoming: Incoming[],
  ids: { next: number }
): Merged => {
  let out = list;
  let keys: Map<string, number> | null = null;
  const index = () => {
    if (!keys) {
      keys = new Map();
      for (const [i, r] of out.entries()) keys.set(r.key, i);
    }
    return keys;
  };
  for (const r of incoming) {
    const key = keyOf(r);
    const held = index().get(key);
    if (held !== undefined) {
      const other = out[held] as Request;
      if (other.forwarded && !r.forwarded) {
        // The served row of a lone forward: it takes the forward's place.
        out = out.slice();
        out[held] = { ...r, id: other.id, key, via: other.server };
        keys = null;
      } else if (r.forwarded && !other.forwarded && !other.via) {
        // The forward of a served row (stored rows never have one).
        out = out.slice();
        out[held] = { ...other, via: r.server };
      }
      continue;
    }
    // Look among the rows near it in time for the other half.
    const at = out.findIndex(
      (o) =>
        o.forwarded !== r.forwarded &&
        Math.abs(o.at - r.at) < PAIR_MS &&
        same(r, o)
    );
    if (at >= 0) {
      const other = out[at] as Request;
      out = out.slice();
      out[at] = r.forwarded
        ? { ...other, via: r.server }
        : { ...r, id: other.id, key, via: other.server, forwarded: false };
      keys = null;
      continue;
    }
    const row: Request = { ...r, id: ids.next++, key };
    // Newest first: from the end, as stored pages are the oldest.
    let i = out.length;
    while (i > 0 && (out[i - 1] as Request).at < row.at) i--;
    out = [...out.slice(0, i), row, ...out.slice(i)];
    keys = null;
  }
  const dropped = Math.max(out.length - KEEP, 0);
  return { rows: dropped ? out.slice(0, KEEP) : out, dropped };
};
