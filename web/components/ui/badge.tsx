import { soft, type Tone } from "@/components/ui/tone";
import { cx } from "@/lib/cx";

// badgeClass is a small label's look: a kind, a role, a server label or a
// drift state. The tone defaults to the quiet one.
export const badgeClass = (tone: Tone = "mute", mono = false): string => {
  return cx(
    "inline-flex items-center gap-1 rounded-sm px-1.5 py-0.5 text-xs font-medium whitespace-nowrap icons:size-3.5 icons:stroke-2",
    soft[tone],
    mono && "font-mono font-normal"
  );
};
