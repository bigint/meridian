import type { Tone } from "@/components/ui/tone";
import type { QueryResult } from "@/lib/api/queries";
import { stamp } from "@/lib/logs/time";
import { asId, UUID_SOURCE } from "@/lib/uuid";

// A forwarding node also logs it ("remote"); like ClickHouse, that line is left out.
export interface Request {
  key: string;
  at: number;
  server: string;
  method: string;
  host: string;
  path: string;
  status: number;
  took: number;
  service: string;
  serviceId: string | null;
  ray: string;
}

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

// The proxy names a service "svc-<id>", maybe with "-<name>" after.
const SERVICE = new RegExp(`^svc-(${UUID_SOURCE})(?:-|$)`, "i");
const serviceId = (name: string): string | null =>
  asId(SERVICE.exec(name)?.[1]) ?? null;

// Cloudflare's ray, else node, ms, request and answer, so live and stored rows match.
const keyOf = (r: Omit<Request, "key">): string => {
  if (r.ray) return `ray:${r.ray}`;
  return `${r.server}|${Math.floor(r.at)}|${r.method}|${r.host}|${r.path}|${r.status}`;
};
const keyed = (r: Omit<Request, "key">): Request => ({ ...r, key: keyOf(r) });

export const parseRequest = (
  line: { t: string; m: string },
  server: string
): Request | null => {
  let o: Record<string, unknown>;
  try {
    o = JSON.parse(line.m);
  } catch {
    return null;
  }
  if (!o || typeof o !== "object" || o.msg !== "Request") return null;
  const service = str(o.service);
  if (service === "remote") return null;
  return keyed({
    at: stamp(str(o.time))?.key ?? stamp(line.t)?.key ?? Date.now(),
    server,
    method: str(o.method),
    host: str(o.host),
    path: str(o.path),
    status: num(o.status),
    took: num(o.duration) / 1e6,
    service,
    serviceId: serviceId(service),
    ray: str(o.cf_ray)
  });
};

export const storedRequest = (row: QueryResult["rows"][number]): Request => {
  const sid = asId(str(row.service_id)) ?? null;
  return keyed({
    at: Date.parse(str(row.ts)) || 0,
    server: str(row.server),
    method: str(row.method),
    host: str(row.host),
    path: str(row.path),
    status: num(row.status),
    took: num(row.duration_us) / 1000,
    service: str(row.service),
    serviceId: sid,
    ray: str(row.cf_ray)
  });
};
