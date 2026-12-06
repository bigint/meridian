import { cx } from "@/lib/cx";

// Truncate is text cut to its box (one line, or two with lines={2}), with a
// way to read all of it: the full text is its tooltip, and it takes focus
// so the keyboard gets the tooltip too.
export const Truncate = ({
  text,
  lines = 1,
  mono = false,
  className
}: {
  text: string;
  lines?: 1 | 2;
  mono?: boolean;
  // Layout only: width.
  className?: string;
}) => {
  return (
    <span
      className={cx(
        "block min-w-0",
        lines === 1 ? "truncate" : "line-clamp-2",
        mono && "font-mono",
        className
      )}
      data-tooltip={text}
      // biome-ignore lint/a11y/noNoninteractiveTabindex: focus is how a keyboard reads the cut-off text
      tabIndex={0}
    >
      {text}
    </span>
  );
};

// NoValue stands where a value would be and there is none: one dash, read
// as "None" (or label) by screen readers.
export const NoValue = ({ label = "None" }: { label?: string }) => {
  return (
    <span className="text-ink-muted">
      <span aria-hidden="true">—</span>
      <span className="sr-only">{label}</span>
    </span>
  );
};
