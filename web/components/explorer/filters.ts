// What the explorer reads: a source and a few filters, kept in the URL as
// plain parameters (?source=http&service=4&status=5xx&search=checkout).
import type { QueryFilters } from "@/lib/api/queries";

export type Filters = QueryFilters;
export type Source = Filters["source"];
export type Level = NonNullable<Filters["levels"]>[number];
export type Status = NonNullable<Filters["status"]>[number];
export type Stream = NonNullable<Filters["stream"]>;

export const SOURCES: Source[] = ["logs", "build_logs", "http"];
export const LEVELS: Level[] = ["error", "warn", "info", "debug"];
export const STATUSES: Status[] = ["2xx", "3xx", "4xx", "5xx"];
export const STREAMS: Stream[] = ["stdout", "stderr"];

export const isSource = (v: unknown): v is Source =>
  SOURCES.includes(v as Source);

const id = (v: string | null): number | undefined => {
  const n = Number(v);
  return v && Number.isSafeInteger(n) && n > 0 ? n : undefined;
};

const list = <T extends string>(v: string | null, of: readonly T[]): T[] =>
  (v ?? "").split(",").filter((x): x is T => of.includes(x as T));

// The filters a URL's parameters hold; logs when it names no source.
export const filtersFrom = (params: URLSearchParams): Filters => {
  const source = params.get("source");
  const stream = params.get("stream");
  return {
    source: isSource(source) ? source : "logs",
    service: id(params.get("service")),
    server: id(params.get("server")),
    deployment: id(params.get("deployment")),
    replica: params.get("replica") ?? undefined,
    levels: list(params.get("level"), LEVELS),
    stream: STREAMS.includes(stream as Stream) ? (stream as Stream) : undefined,
    status: list(params.get("status"), STATUSES),
    search: params.get("search") ?? undefined
  };
};

// Writes `f` into `params`, leaving out what is unset; logs, the default
// source, too.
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

// A stable key for a set of filters.
export const filtersKey = (f: Filters): string => {
  const params = new URLSearchParams();
  writeFilters(params, f);
  return `${f.source}?${params.toString()}`;
};

// The explorer's address for a set of filters and a range: the project's
// Observability page.
export const explorerHref = (
  projectId: number,
  f: Filters,
  range: string
): string => {
  const params = new URLSearchParams();
  writeFilters(params, f);
  params.set("range", range);
  return `/projects/${projectId}/observability?${params.toString()}`;
};
