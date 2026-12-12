import { Icon } from "@/components/icon";
import { ShellNotFound } from "@/components/route-states";
import { Button } from "@/components/ui/button";
import { isStatus } from "@/lib/api/client";

interface Read {
  data: unknown;
  error: unknown;
  refetch: () => unknown;
}

// A 401 keeps the spinner: the query client is already going to sign-in.
export const Pending = ({ queries }: { queries: Read[] }) => {
  const failed = queries.find(
    (q) => q.data === undefined && q.error && !isStatus(q.error, 401)
  );
  if (failed && (isStatus(failed.error, 404) || isStatus(failed.error, 400))) {
    return <ShellNotFound />;
  }
  if (failed) {
    const why = failed.error instanceof Error ? failed.error.message : "";
    return (
      <div
        className="flex flex-col items-center gap-3 rounded-card border border-dashed border-line px-6 py-10 text-center"
        role="alert"
      >
        <div className="flex flex-col gap-1">
          <p className="font-medium">Meridian couldn&apos;t load this page.</p>
          {why && <p className="text-sm text-ink-muted">{why}</p>}
        </div>
        <Button
          type="button"
          onClick={() => {
            for (const q of queries) if (q.error) void q.refetch();
          }}
        >
          Try again
        </Button>
      </div>
    );
  }
  return <Spinner />;
};

interface Settling {
  data: unknown;
  error: unknown;
  isPending: boolean;
  fetchStatus: string;
}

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
