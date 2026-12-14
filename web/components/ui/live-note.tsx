import { cx } from "@/lib/cx";

// A stream that is flowing says nothing; this is for when it isn't.
export type LiveTone = "stopped" | "quiet";

export const LiveNote = ({
  tone,
  children
}: {
  tone: LiveTone;
  children: React.ReactNode;
}) => {
  return (
    <span
      className={cx(
        "text-xs",
        tone === "stopped" ? "text-warn" : "text-ink-muted"
      )}
      role="status"
    >
      {children}
    </span>
  );
};
