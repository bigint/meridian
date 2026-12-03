import { cx } from "@/lib/cx";

// Content on the left (SplitMain), what you act on in a panel on the right
// (SplitAside); the aside drops below on narrow screens.
export function Split({ children }: { children: React.ReactNode }) {
  return <div className="flex flex-wrap gap-5">{children}</div>;
}

// The split's main column, a stack of sections. With as="section" it is a
// section of its own.
export function SplitMain({
  as: Root = "div",
  className,
  ...props
}: {
  as?: "div" | "section";
  // Layout only: margin, alignment.
  className?: string;
} & React.HTMLAttributes<HTMLElement>) {
  return (
    <Root
      {...props}
      className={cx(
        "flex min-w-0 grow-999 basis-140 flex-col gap-5",
        className
      )}
    />
  );
}

// The split's side column, at most 24rem wide beside the main one.
export function SplitAside({
  as: Root = "aside",
  className,
  ...props
}: {
  as?: "aside" | "div";
  // Layout only: margin, alignment.
  className?: string;
} & React.HTMLAttributes<HTMLElement>) {
  return (
    <Root
      {...props}
      className={cx("min-w-0 grow basis-80 lg:max-w-96", className)}
    />
  );
}

// A panel in the aside: a box that stays in view while the page scrolls, from
// 64rem up. Its height cap is the shell exception in app.css (data-panel).
const panel =
  "flex flex-col gap-5 rounded-lg border border-line bg-surface p-4 lg:sticky lg:top-16 lg:overflow-y-auto";

export function Panel({
  className,
  ...props
}: {
  // Layout only: margin, alignment.
  className?: string;
} & React.ComponentProps<"div">) {
  return <div {...props} data-panel="" className={cx(panel, className)} />;
}

// A panel that is a form, as the tunnel pages' choices are.
export function PanelForm({
  className,
  ...props
}: {
  // Layout only: margin, alignment.
  className?: string;
} & React.ComponentProps<"form">) {
  return <form {...props} data-panel="" className={cx(panel, className)} />;
}
