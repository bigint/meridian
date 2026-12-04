"use client";

import { Icon } from "@/components/icon";
import { Pending, Spinner } from "@/components/pending";
import { ApiError } from "@/lib/api/client";

// A read as React Query hands it over: useQuery's result fits.
type Read<T> = {
  isPending: boolean;
  error: unknown;
  data: T | undefined;
  refetch?: () => unknown;
};

// historyCode says why a history read failed, from the code in the API's
// answer: "unavailable" (503 E_HISTORY_UNAVAILABLE, ClickHouse not
// answering), or null for any other failure.
export const historyCode = (error: unknown): "unavailable" | null => {
  if (!(error instanceof ApiError)) return null;
  const body = error.body;
  const code =
    typeof body === "object" && body !== null && "code" in body
      ? body.code
      : undefined;
  if (code === "E_HISTORY_UNAVAILABLE") return "unavailable";
  return null;
};

// HistoryState stands in for a panel that reads history: a spinner while it
// loads, a line when ClickHouse isn't answering, and the
// page's error box for anything else. With data, it shows children, given
// the data when children is a function. Live views never sit inside one.
export const HistoryState = <T,>({
  query,
  children
}: {
  query: Read<T>;
  children: React.ReactNode | ((data: T) => React.ReactNode);
}) => {
  if (historyCode(query.error) === "unavailable") return <HistoryUnavailable />;
  if (query.data !== undefined) {
    return typeof children === "function"
      ? (children as (data: T) => React.ReactNode)(query.data)
      : children;
  }
  if (query.error) {
    return (
      <Pending
        queries={[
          {
            data: undefined,
            error: query.error,
            refetch: query.refetch ?? (() => undefined)
          }
        ]}
      />
    );
  }
  return <Spinner />;
};

// The line a history panel shows while ClickHouse isn't answering.
export const HistoryUnavailable = () => {
  return (
    <p className="flex items-center gap-2 text-xs text-ink-muted" role="status">
      <Icon name="warn" className="text-warn" />
      <span>History is unavailable: ClickHouse isn&apos;t answering.</span>
    </p>
  );
};
