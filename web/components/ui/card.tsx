import { cx } from "@/lib/cx";

// A bordered surface with no shadow. Rows (components/ui/row.tsx) wear the
// same border, so a list and a card look alike. A danger card (one whose
// actions can't be undone) wears a red border.
export const Card = ({
  as: Root = "div",
  danger = false,
  className,
  ...props
}: {
  as?: "div" | "section";
  danger?: boolean;
  // Layout only: margin, alignment.
  className?: string;
} & React.ComponentProps<"div">) => {
  return (
    <Root
      className={cx(
        "rounded-card border bg-canvas",
        danger ? "border-bad-line" : "border-line",
        className
      )}
      {...props}
    />
  );
};

// The card's title line: a real heading (h2 unless as says otherwise), so
// screen readers can jump between cards, then whatever sits at the far end
// (a note, a button). id lets the card's section point aria-labelledby at
// it. Without a title it is a plain title line, for a header that is more
// than a heading.
export const CardHeader = ({
  title,
  as: Heading = "h2",
  id,
  children
}: {
  title?: React.ReactNode;
  as?: "h2" | "h3";
  id?: string;
  children?: React.ReactNode;
}) => {
  return (
    <div className="flex flex-wrap items-center justify-between gap-2 border-b border-line px-4 py-2.5 font-medium">
      {title !== undefined && (
        <Heading
          id={id}
          className="inline-flex min-w-0 items-center gap-2 text-sm font-semibold text-ink"
        >
          {title}
        </Heading>
      )}
      {children}
    </div>
  );
};

// The card's content, its parts spaced evenly.
export const CardBody = ({ children }: { children: React.ReactNode }) => {
  return <div className="flex flex-col gap-4 p-4">{children}</div>;
};

// A quiet line at the bottom: a sentence, and the card's action at the far
// end. A settings form's action is one primary small "Save" (the card's
// title already names what it saves).
export const CardFooter = ({
  action,
  children
}: {
  action?: React.ReactNode;
  children?: React.ReactNode;
}) => {
  return (
    <div className="flex flex-wrap items-center gap-3 border-t border-line px-4 py-2.5 text-xs text-ink-muted">
      <div className="min-w-0">{children}</div>
      {action && (
        <div className="ms-auto flex items-center gap-2">{action}</div>
      )}
    </div>
  );
};
