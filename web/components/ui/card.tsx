import { cx } from "@/lib/cx";

// A bordered surface with no shadow. Rows (components/ui/row.tsx) wear the
// same border, so a list and a card look alike.
export function Card({
  as: Root = "div",
  className,
  ...props
}: {
  as?: "div" | "section";
  // Layout only: margin, alignment.
  className?: string;
} & React.ComponentProps<"div">) {
  return (
    <Root
      className={cx("rounded-lg border border-line bg-canvas", className)}
      {...props}
    />
  );
}

// The card's title line, with room for actions on the right.
export function CardHeader({ children }: { children: React.ReactNode }) {
  return (
    <div className="flex items-center justify-between gap-2 border-b border-line px-4 py-2.5 font-medium">
      {children}
    </div>
  );
}

// The card's content, its parts spaced evenly.
export function CardBody({ children }: { children: React.ReactNode }) {
  return <div className="flex flex-col gap-4 p-4">{children}</div>;
}

// Facts about the card, in a line under its header.
export function CardMeta({ children }: { children: React.ReactNode }) {
  return (
    <div className="flex flex-wrap gap-x-4 gap-y-1 border-b border-line px-4 py-2 text-xs text-ink-muted">
      {children}
    </div>
  );
}

// A quiet line at the bottom.
export function CardFooter({ children }: { children: React.ReactNode }) {
  return (
    <div className="border-t border-line px-4 py-2.5 text-xs text-ink-muted">
      {children}
    </div>
  );
}
