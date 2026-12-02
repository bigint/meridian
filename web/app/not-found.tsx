import Link from "next/link"

// Next.js' own 404 page styles itself inline, which the Content Security
// Policy blocks.
export default function NotFound() {
  return (
    <div className="grid min-h-svh place-items-center bg-surface px-4">
      <main className="flex w-full max-w-sm flex-col gap-6 py-12">
        <div className="flex flex-col gap-5 rounded-lg border border-line bg-canvas p-6">
          <h1 className="page-header__title">Page not found</h1>
          <p>
            <Link href="/">Back to the Board</Link>
          </p>
        </div>
      </main>
    </div>
  )
}
