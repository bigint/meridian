import { type ErrorComponentProps, useRouter } from "@tanstack/react-router";
import { DocumentTitle } from "@/components/document-title";
import { EmptyState, PageHeader, PageTitle } from "@/components/page";
import { Button, ButtonLink } from "@/components/ui/button";
import { titleOf, useDocumentTitle } from "@/lib/use-document-title";

// useRetry renders the failed page again and asks its routes once more.
const useRetry = (reset: () => void) => {
  const router = useRouter();
  return () => {
    reset();
    void router.invalidate();
  };
};

// A whole page alone on the canvas, as the sign-in page is: what stands in
// when there is no shell to keep.
const Alone = ({ children }: { children: React.ReactNode }) => {
  return (
    <div className="grid min-h-svh place-items-center bg-surface px-4">
      <main className="flex w-full max-w-sm flex-col gap-6 py-12">
        <div className="flex flex-col gap-5 rounded-card border border-line bg-canvas p-6">
          {children}
        </div>
      </main>
    </div>
  );
};

// ErrorPage: the shell itself, or the app around it, threw. A page inside the
// shell that throws keeps the shell (ShellError).
export const ErrorPage = ({ reset }: ErrorComponentProps) => {
  useDocumentTitle(titleOf("Something went wrong"));
  const retry = useRetry(reset);
  return (
    <Alone>
      <PageTitle>Something went wrong</PageTitle>
      <p>Meridian couldn&apos;t load this page.</p>
      <Button type="button" variant="primary" block onClick={retry}>
        Try again
      </Button>
    </Alone>
  );
};

// ShellError: a page threw, as when the API answers with anything but 401 or
// 404. The shell stays (the sidebar, the top bar, the live refresh), so only
// the page area says so, and every other page is still a click away.
export const ShellError = ({ error, reset }: ErrorComponentProps) => {
  useDocumentTitle(titleOf("Something went wrong"));
  const retry = useRetry(reset);
  const why = error instanceof Error ? error.message : "";
  return (
    <>
      <PageHeader title="Something went wrong" />
      <div
        className="flex flex-col items-center gap-3 rounded-card border border-dashed border-line px-6 py-10 text-center"
        role="alert"
      >
        <div className="flex flex-col gap-1">
          <p className="font-medium">Meridian couldn&apos;t load this page.</p>
          {why && <p className="text-sm text-ink-muted">{why}</p>}
        </div>
        <Button type="button" variant="primary" onClick={retry}>
          Try again
        </Button>
      </div>
    </>
  );
};

// NotFound: an address outside the shell that no route answers.
export const NotFound = () => {
  return (
    <Alone>
      <DocumentTitle title="Not found · Meridian" />
      <PageTitle>This page doesn&apos;t exist</PageTitle>
      <ButtonLink href="/" variant="primary" block>
        Back to Overview
      </ButtonLink>
    </Alone>
  );
};

// ShellNotFound: a page or a record that doesn't exist (a mistyped or stale
// address, or a read that answered 404), inside the shell, so the way on is
// right there.
export const ShellNotFound = () => {
  return (
    <>
      <DocumentTitle title="Not found · Meridian" />
      <EmptyState
        icon="search"
        title="This page doesn't exist."
        action={<ButtonLink href="/">Back to Overview</ButtonLink>}
      >
        It may have been deleted, or the address has a typo.
      </EmptyState>
    </>
  );
};
