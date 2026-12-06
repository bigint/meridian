import { announcerIds } from "@/lib/announce";

// The page's two live regions, empty until announce() (lib/announce.ts)
// writes into them. They are there from the first paint, so screen readers
// are already listening when something is said.
export const Announcer = () => {
  return (
    <>
      <div
        id={announcerIds.polite}
        className="sr-only"
        role="status"
        aria-live="polite"
        aria-atomic="true"
      />
      <div
        id={announcerIds.urgent}
        className="sr-only"
        role="alert"
        aria-live="assertive"
        aria-atomic="true"
      />
    </>
  );
};
