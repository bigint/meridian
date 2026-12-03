"use client";

import { notFound } from "next/navigation";
import { Button } from "@/components/ui/button";
import { isStatus } from "@/lib/api/client";

type Read = { data: unknown; error: unknown; refetch: () => unknown };

// Pending stands in for a page while its reads have no data yet: a skeleton
// while they load, the not-found page on a 404, and a way to try again on
// any other failure. A 401 keeps the skeleton: the query client is already
// on its way to the sign-in page.
export function Pending({ queries }: { queries: Read[] }) {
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
  return <Skeleton />;
}

// Skeleton is the shape of a page that is on its way: a title, a line under
// it, and a block of content.
export function Skeleton() {
  return (
    <div
      className="flex flex-col gap-5 motion-safe:animate-pulse"
      role="status"
      aria-label="Loading"
      aria-busy="true"
      data-skeleton=""
    >
      <div className="flex flex-col gap-2">
        <div className="h-6 w-48 rounded-md bg-raised" />
        <div className="h-4 w-80 max-w-full rounded-md bg-raised" />
      </div>
      <div className="h-40 rounded-lg border border-line bg-surface" />
    </div>
  );
}
