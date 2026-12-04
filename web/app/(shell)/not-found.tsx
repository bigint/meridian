import { DocumentTitle } from "@/components/document-title";
import { EmptyState } from "@/components/page";
import { ButtonLink } from "@/components/ui/button";

// A page or a record that doesn't exist (a mistyped or stale address, or a
// read that answered 404), inside the shell, so the way on is right there.
const ShellNotFound = () => {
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

export default ShellNotFound;
