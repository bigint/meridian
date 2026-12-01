"use client"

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
          <button
            type="button"
            className="btn btn--primary btn--block"
            onClick={() => retry()}
          >
            Try again
          </button>
        </div>
      </main>
    </div>
  )
}
