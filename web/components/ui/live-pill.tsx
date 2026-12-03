import { cx } from "@/lib/cx";

// What a live view says about its stream: live (ok), stopped (warn), or on
// its way (quiet). The live dot pulses; the pulse is the live exception in
// app.css (data-pulse).
export type LiveTone = "live" | "stopped" | "quiet";

const pills: Record<LiveTone, string> = {
  live: "border-ok-line bg-ok-soft text-ok",
  stopped: "border-warn-line bg-warn-soft text-warn",
  quiet: "border-line bg-surface text-ink-muted"
};

const dots: Record<LiveTone, string> = {
  live: "bg-ok",
  stopped: "bg-warn",
  quiet: "bg-ink-faint"
};

export const LivePill = ({
  tone,
  children
}: {
  tone: LiveTone;
  children: React.ReactNode;
}) => {
  return (
    <span
      className={cx(
        "inline-flex items-center gap-2 rounded-full border py-0.5 ps-2.5 pe-3 text-xs/4 font-medium",
        pills[tone]
      )}
      role="status"
    >
      <span
        className={cx(
          "relative size-2 shrink-0 rounded-full after:absolute after:inset-0 after:rounded-full after:bg-inherit after:opacity-0",
          dots[tone]
        )}
        data-pulse={tone === "live" ? "" : undefined}
        aria-hidden="true"
      ></span>
      <span>{children}</span>
    </span>
  );
};
