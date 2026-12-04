"use client";

import { PageHeader } from "@/components/page";
import { Button } from "@/components/ui/button";
import { titleOf, useDocumentTitle } from "@/lib/use-document-title";

// A page threw, as when the API answers with anything but 401 or 404. The
// shell stays (the sidebar, the top bar, the live refresh), so only the page
// area says so, and every other page is still a click away.
const ShellError = ({
  error,
  retry
}: {
  error: unknown;
  retry: () => void;
}) => {
  useDocumentTitle(titleOf("Something went wrong"));
  // A server error's message is a stand-in with a digest; a browser one is
  // the API's own words.
  const why =
    error instanceof Error && !("digest" in error) ? error.message : "";
  return (
    <>
      <PageHeader title="Something went wrong" />
      <div
        className="flex flex-col items-center gap-3 rounded-card border border-dashed border-line px-6 py-10 text-center"
        role="alert"
      >
        <div className="flex flex-col gap-1">
          <p className="font-medium">Meridian couldn&apos;t load this page.</p>
          {why && <p className="text-sm text-ink-muted">{why}</p>}
        </div>
        <Button type="button" variant="primary" onClick={() => retry()}>
          Try again
        </Button>
      </div>
    </>
  );
};

export default ShellError;
