import type { Tone } from "@/components/ui/tone";
import type { QueryResult } from "@/lib/api/queries";
import { parseTime } from "@/lib/logs/time";
import { asId, UUID_SOURCE } from "@/lib/uuid";

// How requests read on the Traffic page, live from the proxy's lines and stored
// from ClickHouse's http rows, in one list: newest first, each request once.

// The most rows the list holds; past it, the oldest go.
export const KEEP = 10_000;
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
  // The proxy's name live ("svc-<id>-web"), the service's name stored.
  service: string;
  serviceId: string | null;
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
const SERVICE = new RegExp(`^svc-(${UUID_SOURCE})-`, "i");
const serviceId = (name: string): string | null =>
  asId(SERVICE.exec(name)?.[1]) ?? null;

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
  const sid = asId(str(row.service_id)) ?? null;
  return {
    at: Date.parse(str(row.ts)) || 0,
    server: str(row.server),
    method: str(row.method),
    host: str(row.host),
    path: str(row.path),
    status: num(row.status),
    took: num(row.duration_us) / 1000,
    service: str(row.service),
    serviceId: sid,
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

// What merging new rows did: the list, and how many of the oldest shown
// rows were let go to keep it at KEEP.
type Merged = { rows: Request[]; dropped: number };

// Where a row sits while a batch merges: in the list as it was, or among the
// batch's new rows.
type Slot = { rows: Request[]; i: number };

// The first row of a list kept newest first that is older than at.
const olderThan = (rows: readonly Request[], at: number): number => {
  let lo = 0;
  let hi = rows.length;
  while (lo < hi) {
    const mid = (lo + hi) >> 1;
    if ((rows[mid] as Request).at >= at) lo = mid + 1;
    else hi = mid;
  }
  return lo;
};

// The other half of r among the rows near it in time: the newest one.
const otherHalf = (
  rows: readonly Request[],
  fresh: readonly Request[],
  r: Incoming
): Slot | null => {
  const fits = (o: Request) =>
    o.forwarded !== r.forwarded &&
    Math.abs(o.at - r.at) < PAIR_MS &&
    same(r, o);
  let held: number | null = null;
  for (let i = olderThan(rows, r.at + PAIR_MS); i < rows.length; i++) {
    const o = rows[i] as Request;
    if (o.at <= r.at - PAIR_MS) break;
    if (fits(o)) {
      held = i;
      break;
    }
  }
  let added: number | null = null;
  for (const [i, o] of fresh.entries()) {
    if (fits(o) && (added === null || o.at > (fresh[added] as Request).at)) {
      added = i;
    }
  }
  // A held row comes before a new one of the same time.
  if (
    added !== null &&
    (held === null || (fresh[added] as Request).at > (rows[held] as Request).at)
  ) {
    return { rows: fresh as Request[], i: added };
  }
  return held === null ? null : { rows: rows as Request[], i: held };
};

// mergeRequests puts new requests, live or stored, into a list kept newest
// first, each request once:
// - a row whose key the list holds is the same request and is skipped,
//   unless the held one is a lone forward, which the served row replaces;
// - a forward and the row of the node that served it become that row, with
//   the forwarding node as via; a forward whose other half hasn't come
//   shows on its own, marked forwarded.
// ids numbers new rows. shown says which rows the page shows (a service's,
// when it is narrowed to one): past KEEP of those the oldest go, and rows it
// doesn't show never push one out (they are kept up to KEEP of their own,
// to pair with). A whole batch merges in one pass and one sort.
export const mergeRequests = (
  list: Request[],
  incoming: Incoming[],
  ids: { next: number },
  shown: (r: Request) => boolean = () => true
): Merged => {
  const rows = list.slice();
  const fresh: Request[] = [];
  let changed = false;
  const slots = new Map<string, Slot>();
  for (const [i, r] of rows.entries()) slots.set(r.key, { rows, i });
  const put = (slot: Slot, row: Request, was: string) => {
    slot.rows[slot.i] = row;
    changed = true;
    if (was !== row.key) {
      slots.delete(was);
      slots.set(row.key, slot);
    }
  };

  for (const r of incoming) {
    const key = keyOf(r);
    const held = slots.get(key);
    if (held) {
      const other = held.rows[held.i] as Request;
      if (other.forwarded && !r.forwarded) {
        // The served row of a lone forward: it takes the forward's place.
        put(held, { ...r, id: other.id, key, via: other.server }, other.key);
      } else if (r.forwarded && !other.forwarded && !other.via) {
        // The forward of a served row (stored rows never have one).
        put(held, { ...other, via: r.server }, other.key);
      }
      continue;
    }
    const pair = otherHalf(rows, fresh, r);
    if (pair) {
      const other = pair.rows[pair.i] as Request;
      put(
        pair,
        r.forwarded
          ? { ...other, via: r.server }
          : { ...r, id: other.id, key, via: other.server, forwarded: false },
        other.key
      );
      continue;
    }
    slots.set(key, { rows: fresh, i: fresh.length });
    fresh.push({ ...r, id: ids.next++, key });
    changed = true;
  }
  if (!changed) return { rows: list, dropped: 0 };

  // Newest first; of the same time, held rows before new ones, and new ones
  // in the order they came (the sort is stable).
  const merged = rows.concat(fresh).sort((a, b) => b.at - a.at);

  const kept: Request[] = [];
  let visible = 0;
  let hidden = 0;
  let dropped = 0;
  for (const r of merged) {
    if (shown(r)) {
      if (visible === KEEP) dropped++;
      else {
        visible++;
        kept.push(r);
      }
    } else if (visible < KEEP && hidden < KEEP) {
      hidden++;
      kept.push(r);
    }
  }
  return {
    rows: kept.length === merged.length ? merged : kept,
    dropped
  };
};
