import { cx } from "@/lib/cx";

// A list of rows in one bordered box.
export function Rows({ children }: { children: React.ReactNode }) {
  return (
    <ul className="overflow-hidden rounded-lg border border-line bg-canvas">
      {children}
    </ul>
  );
}

// A row: something leading, a body (RowBody) and something trailing
// (RowTrail). It is a list item, or with as="div" a block of its own.
export function Row({
  as: Root = "li",
  align = "center",
  className,
  children,
  ...props
}: {
  as?: "li" | "div";
  align?: "center" | "start";
  // Layout only: margin.
  className?: string;
} & React.HTMLAttributes<HTMLElement>) {
  return (
    <Root
      className={cx(
        "flex gap-3 border-b border-line px-4 py-3 last:border-b-0",
        align === "center" ? "items-center" : "items-start",
        className
      )}
      {...props}
    >
      {children}
    </Root>
  );
}

// The middle of a row: a RowTitle and, under it, a RowMeta line.
export function RowBody({ children }: { children: React.ReactNode }) {
  return <div className="min-w-0 flex-1">{children}</div>;
}

export function RowTitle({
  className,
  children
}: {
  // A hook for the markup inside, not a look.
  className?: string;
  children: React.ReactNode;
}) {
  return <div className={className}>{children}</div>;
}

export function RowMeta({ children }: { children: React.ReactNode }) {
  return (
    <div className="mt-0.5 text-xs wrap-anywhere text-ink-muted">
      {children}
    </div>
  );
}

// What a row ends with. shrink lets a trail of long values give way before
// the row's name does.
export function RowTrail({
  shrink = false,
  className,
  children
}: {
  shrink?: boolean;
  // Layout only: margin.
  className?: string;
  children: React.ReactNode;
}) {
  return (
    <div
      className={cx(
        "flex items-center gap-2 text-xs text-ink-muted",
        shrink ? "min-w-0 justify-end" : "shrink-0",
        className
      )}
    >
      {children}
    </div>
  );
}
