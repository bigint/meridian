"use client"

import "./styles/app.css"
import { Button } from "@/components/ui/button"

// The root layout threw, so this replaces it, document and all. Next.js' own
// error page styles itself inline, which the Content Security Policy blocks.
export default function GlobalError({ retry }: { retry: () => void }) {
  return (
    <html lang="en">
      <head>
        <meta name="color-scheme" content="light dark" />
        <title>Something went wrong · Meridian</title>
      </head>
      <body>
        <div className="auth">
          <main className="auth__column">
            <div className="auth__card">
              <h1 className="page-header__title">Something went wrong</h1>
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
  )
}
