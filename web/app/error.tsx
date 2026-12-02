"use client"

import { Button } from "@/components/ui/button"

// A page or layout threw, as when the API answers with anything but 401.
// Next.js' own error page styles itself inline, which the Content Security
// Policy blocks.
export default function ErrorPage({ retry }: { retry: () => void }) {
  return (
    <div className="auth">
      <main className="auth__column">
        <div className="auth__card">
          <h1 className="page-header__title">Something went wrong</h1>
          <p>Meridian couldn&apos;t load this page.</p>
          <Button type="button" variant="primary" block onClick={() => retry()}>
            Try again
          </Button>
        </div>
      </main>
    </div>
  )
}
