import { Icon } from "@/components/icon";
import { Pending, Spinner } from "@/components/pending";
import { ApiError } from "@/lib/api/client";

type Read<T> = {
  error: unknown;
  data: T | undefined;
  refetch?: () => unknown;
};

export const historyCode = (error: unknown): "unavailable" | null => {
  return error instanceof ApiError && error.code === "E_HISTORY_UNAVAILABLE"
    ? "unavailable"
    : null;
};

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

export const HistoryUnavailable = () => {
  return (
    <p className="flex items-center gap-2 text-xs text-ink-muted" role="status">
      <Icon name="warn" className="text-warn" />
      <span>History is unavailable: ClickHouse isn&apos;t answering.</span>
    </p>
  );
};
