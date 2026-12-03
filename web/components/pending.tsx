"use client";

import { notFound } from "next/navigation";
import { Icon } from "@/components/icon";
import { Button } from "@/components/ui/button";
import { isStatus } from "@/lib/api/client";

type Read = { data: unknown; error: unknown; refetch: () => unknown };

// Pending stands in for a page while its reads have no data yet: a spinner
// while they load, the not-found page on a 404, and a way to try again on
// any other failure. A 401 keeps the spinner: the query client is already
// on its way to the sign-in page.
export const Pending = ({ queries }: { queries: Read[] }) => {
  const failed = queries.find(
    (q) => q.data === undefined && q.error && !isStatus(q.error, 401)
  );
  if (failed && isStatus(failed.error, 404)) notFound();
  if (failed) {
    return (
      <div
        className="flex flex-col items-center gap-3 rounded-lg border border-dashed border-line px-6 py-10 text-center"
        role="alert"
      >
        <p className="font-medium">Meridian couldn&apos;t load this page.</p>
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

// Spinner stands where something is on its way: a turning circle in the
// middle of the space it will take.
export const Spinner = () => {
  return (
    <div
      className="flex justify-center py-12 text-ink-faint"
      role="status"
      aria-label="Loading"
    >
      <Icon name="spinner" size={20} className="motion-safe:animate-spin" />
    </div>
  );
};
