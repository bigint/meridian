"use client"

import "./styles/application.css"
import "./styles/badges.css"
import "./styles/base.css"
import "./styles/blocks.css"
import "./styles/board.css"
import "./styles/buttons.css"
import "./styles/colors.css"
import "./styles/layout.css"
import "./styles/live.css"
import "./styles/logs.css"
import "./styles/map.css"
import "./styles/utilities.css"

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
      </body>
    </html>
  )
}
