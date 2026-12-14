import { Icon } from "@/components/icon";
import { Pending, Spinner } from "@/components/pending";
import { isStatus } from "@/lib/api/client";

type Read<T> = {
  error: unknown;
  data: T | undefined;
  refetch: () => unknown;
};

// ClickHouse isn't answering.
export const historyDown = (error: unknown): boolean => isStatus(error, 503);

export const HistoryState = <T,>({
  query,
  children
}: {
  query: Read<T>;
  children: React.ReactNode | ((data: T) => React.ReactNode);
}) => {
  if (historyDown(query.error)) return <HistoryUnavailable />;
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
            refetch: query.refetch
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
