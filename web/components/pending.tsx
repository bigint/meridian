import { Icon } from "@/components/icon";
import { LoadError, ShellNotFound } from "@/components/route-states";
import { Alert } from "@/components/ui/alert";
import { Button } from "@/components/ui/button";
import { isStatus } from "@/lib/api/client";

type Read = {
  data: unknown;
  error: unknown;
  refetch: () => unknown;
};

// A 401 keeps the spinner: the query client is already going to sign-in.
export const Pending = ({ queries }: { queries: Read[] }) => {
  const failed = queries.find(
    (q) => q.data === undefined && q.error && !isStatus(q.error, 401)
  );
  if (failed && (isStatus(failed.error, 404) || isStatus(failed.error, 400))) {
    return <ShellNotFound />;
  }
  if (failed) {
    return (
      <LoadError
        why={failed.error instanceof Error ? failed.error.message : ""}
        onRetry={() => {
          for (const q of queries) if (q.error) void q.refetch();
        }}
      />
    );
  }
  return <Spinner />;
};

// The same for a part of a page, such as a card, a field or a dialog: a failure takes a line.
export const PendingPart = ({
  queries,
  what
}: {
  queries: Read[];
  what: string;
}) => {
  const failed = queries.find(
    (q) => q.data === undefined && q.error && !isStatus(q.error, 401)
  );
  if (!failed) return <Spinner />;
  return (
    <Alert
      tone="bad"
      actions={
        <Button
          type="button"
          size="small"
          onClick={() => {
            for (const q of queries) if (q.error) void q.refetch();
          }}
        >
          Try again
        </Button>
      }
    >
      <p>
        Meridian couldn&apos;t load {what}.{" "}
        {failed.error instanceof Error && failed.error.message}
      </p>
    </Alert>
  );
};

type Settling = {
  data: unknown;
  error: unknown;
  isPending: boolean;
  fetchStatus: string;
};

// Wait for every read so the page appears whole, not growing as each answers.
export const settled = (reads: Settling[]): boolean => {
  return reads.every(
    (q) =>
      q.data !== undefined ||
      q.error != null ||
      (q.isPending && q.fetchStatus === "idle")
  );
};

// A live region reads its content, not its name.
export const Spinner = () => {
  return (
    <div className="flex justify-center py-12 text-ink-faint" role="status">
      <Icon name="spinner" size={20} className="motion-safe:animate-spin" />
      <span className="sr-only">Loading…</span>
    </div>
  );
};
