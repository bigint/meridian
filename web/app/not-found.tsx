import { DocumentTitle } from "@/components/document-title";
import { PageTitle } from "@/components/page";
import { ButtonLink } from "@/components/ui/button";

// Not found outside the shell (an address no route matches at all). Inside
// the shell, app/(shell)/not-found.tsx answers. Next.js' own 404 page styles
// itself inline, which the Content Security Policy blocks.
const NotFound = () => {
  return (
    <div className="grid min-h-svh place-items-center bg-surface px-4">
      <DocumentTitle title="Not found · Meridian" />
      <main className="flex w-full max-w-sm flex-col gap-6 py-12">
        <div className="flex flex-col gap-5 rounded-card border border-line bg-canvas p-6">
          <PageTitle>This page doesn&apos;t exist</PageTitle>
          <ButtonLink href="/" variant="primary" block>
            Back to Overview
          </ButtonLink>
        </div>
      </main>
    </div>
  );
};

export default NotFound;
