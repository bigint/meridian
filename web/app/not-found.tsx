import Link from "next/link";
import { PageTitle } from "@/components/page";

// Next.js' own 404 page styles itself inline, which the Content Security
// Policy blocks.
const NotFound = () => {
  return (
    <div className="grid min-h-svh place-items-center bg-surface px-4">
      <main className="flex w-full max-w-sm flex-col gap-6 py-12">
        <div className="flex flex-col gap-5 rounded-lg border border-line bg-canvas p-6">
          <PageTitle>Page not found</PageTitle>
          <p>
            <Link href="/">Back to the Board</Link>
          </p>
        </div>
      </main>
    </div>
  );
};

export default NotFound;
