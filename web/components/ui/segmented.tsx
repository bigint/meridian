import { cx } from "@/lib/cx";

// Views of the same thing, side by side in one box. Its items are buttons
// (aria-pressed) or links (aria-current), styled by segmentClass.
export const Segmented = ({
  as: Root = "div",
  className,
  children,
  ...props
}: {
  as?: "div" | "nav";
  // Layout only: margin.
  className?: string;
} & React.ComponentProps<"div">) => {
  return (
    <Root
      className={cx(
        "inline-flex rounded-md border border-line bg-surface p-0.5",
        className
      )}
      {...props}
    >
      {children}
    </Root>
  );
};

// segmentClass is one item's look. The chosen one has a raised, ringed fill.
export const segmentClass = (): string => {
  return cx(
    "cursor-pointer rounded-sm border-0 bg-transparent px-2.5 py-1 text-xs font-medium text-ink-muted hover:text-ink",
    "aria-pressed:bg-canvas aria-pressed:text-ink aria-pressed:ring-1 aria-pressed:ring-line aria-pressed:ring-inset",
    "aria-[current=true]:bg-canvas aria-[current=true]:text-ink aria-[current=true]:ring-1 aria-[current=true]:ring-line aria-[current=true]:ring-inset"
  );
};
