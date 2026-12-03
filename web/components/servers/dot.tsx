import { cx } from "@/lib/cx";

const tones = {
  ok: "bg-ok",
  warn: "bg-warn",
  bad: "bg-bad",
  mute: "bg-ink-faint"
};

// A small round status mark; the words beside it say the same.
export const Dot = ({ tone }: { tone: keyof typeof tones }) => {
  return (
    <span
      className={cx("inline-block size-2 shrink-0 rounded-full", tones[tone])}
      aria-hidden="true"
    />
  );
};
