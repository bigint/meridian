import { announcerIds } from "@/lib/announce";

// Present from first paint, so screen readers are already listening.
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
