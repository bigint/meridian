"use client";

import { PageTitle } from "@/components/page";
import { Button } from "@/components/ui/button";

// A page or layout threw, as when the API answers with anything but 401.
// Next.js' own error page styles itself inline, which the Content Security
// Policy blocks.
const ErrorPage = ({ retry }: { retry: () => void }) => {
  return (
    <div className="grid min-h-svh place-items-center bg-surface px-4">
      <main className="flex w-full max-w-sm flex-col gap-6 py-12">
        <div className="flex flex-col gap-5 rounded-lg border border-line bg-canvas p-6">
          <PageTitle>Something went wrong</PageTitle>
          <p>Meridian couldn&apos;t load this page.</p>
          <Button type="button" variant="primary" block onClick={() => retry()}>
            Try again
          </Button>
        </div>
      </main>
    </div>
  );
};

export default ErrorPage;
