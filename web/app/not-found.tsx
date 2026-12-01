import Link from "next/link"

// Next.js' own 404 page styles itself inline, which the Content Security
// Policy blocks.
export default function NotFound() {
  return (
    <div className="auth">
      <main className="auth__column">
        <div className="auth__card">
          <h1 className="page-header__title">Page not found</h1>
          <p>
            <Link href="/">Back to the Board</Link>
          </p>
        </div>
      </main>
    </div>
  )
}
