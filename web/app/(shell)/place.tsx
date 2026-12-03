import { EmptyState, PageHeader } from "@/components/page";
import { placeFor } from "@/components/places";

// A place that has no page yet: its header and a note.
export const Place = ({ pathname }: { pathname: string }) => {
  const place = placeFor(pathname);
  return (
    <>
      <PageHeader title={place?.label ?? "Meridian"} />
      <EmptyState
        title="This page arrives in a later phase of the rewrite."
        icon={place?.icon}
      />
    </>
  );
};
