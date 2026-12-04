import { cx } from "@/lib/cx";
import { Glide } from "./glide";

// Views of the same thing, side by side in one box. Its items are buttons
// (aria-pressed) or links (aria-current), styled by segmentClass. The chosen
// one's fill slides from item to item (Glide).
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
        "group/seg relative inline-flex rounded-md border border-line bg-raised p-0.5",
        className
      )}
      {...props}
    >
      <Glide className="rounded-sm bg-thumb shadow-xs ring-1 ring-line-strong ring-inset" />
      {children}
    </Root>
  );
};

// segmentClass is one item's look, one size everywhere: the row is as tall
// as a button (h-8). The chosen one has a raised, ringed fill: its own until
// the page runs, then the row's sliding Glide. An icon in it is size-3.5.
export const segmentClass = (): string => {
  return cx(
    "relative inline-flex h-6.5 cursor-pointer items-center justify-center gap-1.5 rounded-sm border-0 bg-transparent px-2.5 text-xs font-medium whitespace-nowrap text-ink-muted transition-colors duration-150 hover:text-ink icons:size-3.5",
    "aria-pressed:bg-thumb aria-pressed:text-ink aria-pressed:shadow-xs aria-pressed:ring-1 aria-pressed:ring-line-strong aria-pressed:ring-inset",
    "aria-[current=true]:bg-thumb aria-[current=true]:text-ink aria-[current=true]:shadow-xs aria-[current=true]:ring-1 aria-[current=true]:ring-line-strong aria-[current=true]:ring-inset",
    "group-data-glide/seg:bg-transparent! group-data-glide/seg:shadow-none! group-data-glide/seg:ring-0!"
  );
};
