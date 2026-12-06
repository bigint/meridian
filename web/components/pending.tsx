import { Icon } from "@/components/icon";
import { ShellNotFound } from "@/components/route-states";
import { Button } from "@/components/ui/button";
import { isStatus } from "@/lib/api/client";

type Read = { data: unknown; error: unknown; refetch: () => unknown };

// Pending stands in for a page while its reads have no data yet: a spinner
// while they load, the not-found card on a 404 or a 400 (an id that isn't
// one), and why it failed with a way to try again on any other failure. A
// 401 keeps the spinner: the query client is already on its way to the
// sign-in page.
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

// A read as useQuery hands it over, for settled.
type Settling = {
  data: unknown;
  error: unknown;
  isPending: boolean;
  fetchStatus: string;
};

// settled says whether every read has answered, with data or with an error,
// or isn't asking at all (a read switched off). A page waits for all the
// reads that give it its shape before it shows, so it appears whole, once,
// rather than growing and moving as each one answers. A failed read doesn't
// hold it up: the panel that shows it says why.
export const settled = (reads: Settling[]): boolean => {
  return reads.every(
    (q) =>
      q.data !== undefined ||
      q.error != null ||
      (q.isPending && q.fetchStatus === "idle")
  );
};

// Spinner stands where something is on its way: a turning circle in the
// middle of the space it will take. A live region, so screen readers hear
// "Loading" (a region reads its content, not its name).
export const Spinner = () => {
  return (
    <div className="flex justify-center py-12 text-ink-faint" role="status">
      <Icon name="spinner" size={20} className="motion-safe:animate-spin" />
      <span className="sr-only">Loading…</span>
    </div>
  );
};
