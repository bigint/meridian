import { parseTime } from "@/lib/logs/time";

// How Torii's request lines read as requests, wherever they are shown: the
// live tail today, and the one request stream (live and stored) later.

// The rows the tail keeps, newest first.
export const KEEP = 500;
// How far apart a forward and the row of the node that served it may be
// logged and still be one request, when Cloudflare gave no ray to match.
const PAIR_MS = 5_000;

// One request as Torii logged it. A request for a service on another node
// is logged twice: by the node it reached, which forwards it ("remote"),
// and by the node that served it. The tail shows it once, as the node that
// served it, with the forwarding node as via.
export type Request = {
  id: number;
  at: number; // ms
  server: string;
  method: string;
  host: string;
  path: string;
  status: number;
  took: number; // ms
  service: string; // Torii's name: "svc-12-web"
  country: string;
  ray: string;
  // Logged by a node that passed the request on, and no row of the node
  // that served it has come yet.
  forwarded: boolean;
  via?: string;
};

export type Class = "all" | "2xx" | "3xx" | "4xx" | "5xx";
export const CLASSES: Class[] = ["all", "2xx", "3xx", "4xx", "5xx"];
export const classOf = (status: number): Class =>
  status >= 500 ? "5xx" : status >= 400 ? "4xx" : status >= 300 ? "3xx" : "2xx";

const str = (v: unknown) => (typeof v === "string" ? v : "");
const num = (v: unknown) => (typeof v === "number" ? v : 0);

// A Torii access-log line as a request; null for anything else. server is
// the node whose Torii logged it.
export function parseRequest(line: { t: string; m: string }, server: string) {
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
    country: str(o.country),
    ray: str(o.cf_ray),
    forwarded: service === "remote"
  };
}

// The same request, logged by the node that forwarded it and the one that
// served it: the same Cloudflare ray, else the same request and answer
// logged close together on two nodes.
function same(a: Omit<Request, "id">, b: Request): boolean {
  if (a.ray || b.ray) return a.ray === b.ray;
  return (
    a.server !== b.server &&
    a.method === b.method &&
    a.host === b.host &&
    a.path === b.path &&
    a.status === b.status &&
    Math.abs(a.at - b.at) < PAIR_MS
  );
}

// HH:MM:SS in UTC, as the rest of the page.
export const clock = (ms: number) => new Date(ms).toISOString().slice(11, 19);

// Torii names a service "svc-<id>-…": its id, to name and link it.
export const serviceId = (name: string) => {
  const m = /^svc-(\d+)-/.exec(name);
  return m ? Number(m[1]) : null;
};

// mergeRequests puts new requests into a list kept newest first, each
// request once: a forward and the row of the node that served it become
// that row, with the forwarding node as via. A forward whose other half
// hasn't come shows on its own, marked forwarded. ids numbers new rows.
export function mergeRequests(
  list: Request[],
  incoming: Omit<Request, "id">[],
  ids: { next: number }
): Request[] {
  let out = list;
  for (const r of incoming) {
    // Look among the newest rows for the other half of this request.
    const at = out
      .slice(0, 200)
      .findIndex((o) => o.forwarded !== r.forwarded && same(r, o));
    if (at >= 0) {
      const other = out[at] as Request;
      out = out.slice();
      out[at] = r.forwarded
        ? { ...other, via: r.server }
        : { ...r, id: other.id, via: other.server, forwarded: false };
      continue;
    }
    const row = { ...r, id: ids.next++ };
    let i = 0;
    while (i < out.length && (out[i] as Request).at > row.at) i++;
    out = [...out.slice(0, i), row, ...out.slice(i)];
  }
  return out.length > KEEP ? out.slice(0, KEEP) : out;
}
