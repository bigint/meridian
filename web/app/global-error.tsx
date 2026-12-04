"use client";

import "./styles/app.css";
import { PageTitle } from "@/components/page";
import { Button } from "@/components/ui/button";

// The root layout threw, so this replaces it, document and all. Next.js' own
// error page styles itself inline, which the Content Security Policy blocks.
const GlobalError = ({ retry }: { retry: () => void }) => {
  return (
    <html lang="en">
      <head>
        <meta name="color-scheme" content="light dark" />
        <title>Something went wrong · Meridian</title>
      </head>
      <body>
        <div className="grid min-h-svh place-items-center bg-surface px-4">
          <main className="flex w-full max-w-sm flex-col gap-6 py-12">
            <div className="flex flex-col gap-5 rounded-card border border-line bg-canvas p-6">
              <PageTitle>Something went wrong</PageTitle>
              <p>Meridian couldn&apos;t load this page.</p>
              <Button
                type="button"
                variant="primary"
                block
                onClick={() => retry()}
              >
                Try again
              </Button>
            </div>
          </main>
        </div>
      </body>
    </html>
  );
};

export default GlobalError;
