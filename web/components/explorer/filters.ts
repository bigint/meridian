import type { QueryRequest } from "@/lib/api/types";
import { asId } from "@/lib/uuid";
import { toParam } from "./model";

export type Filters = Omit<
  QueryRequest,
  "from" | "to" | "before" | "limit" | "histogram"
>;
export type Source = Filters["source"];
export type Level = NonNullable<Filters["levels"]>[number];
export type Status = NonNullable<Filters["status"]>[number];
export type Stream = NonNullable<Filters["stream"]>;

const SOURCES: Source[] = ["logs", "http"];
export const LEVELS: Level[] = ["error", "warn", "info", "debug"];
export const STATUSES: Status[] = ["2xx", "3xx", "4xx", "5xx"];
export const STREAMS: Stream[] = ["stdout", "stderr"];

const isSource = (v: unknown): v is Source => SOURCES.includes(v as Source);

const list = <T extends string>(v: string | null, of: readonly T[]): T[] =>
  (v ?? "").split(",").filter((x): x is T => of.includes(x as T));

export const filtersFrom = (params: URLSearchParams): Filters => {
  const source = params.get("source");
  const stream = params.get("stream");
  return {
    source: isSource(source) ? source : "logs",
    service: asId(params.get("service")),
    server: asId(params.get("server")),
    deployment: asId(params.get("deployment")),
    replica: params.get("replica") ?? undefined,
    levels: list(params.get("level"), LEVELS),
    stream: STREAMS.includes(stream as Stream) ? (stream as Stream) : undefined,
    status: list(params.get("status"), STATUSES),
    search: params.get("search") ?? undefined
  };
};

export const writeFilters = (params: URLSearchParams, f: Filters) => {
  const put = (key: string, value: string | number | undefined) => {
    if (value === undefined || value === "") params.delete(key);
    else params.set(key, String(value));
  };
  put("source", f.source === "logs" ? undefined : f.source);
  put("service", f.service);
  put("server", f.server);
  put("deployment", f.deployment);
  put("replica", f.replica);
  put("level", f.levels?.join(","));
  put("stream", f.stream);
  put("status", f.status?.join(","));
  put("search", f.search?.trim());
};

export const filtersKey = (f: Filters): string => {
  const params = new URLSearchParams();
  writeFilters(params, f);
  return `${f.source}?${params.toString()}`;
};

export const explorerHref = (
  projectId: string,
  f: Filters,
  range: string,
  window?: { from: number; to: number }
): string => {
  const params = new URLSearchParams();
  writeFilters(params, f);
  params.set("range", range);
  if (window) {
    params.set("from", toParam(window.from));
    params.set("to", toParam(window.to));
  }
  return `/projects/${projectId}/observability?${params.toString()}`;
};
