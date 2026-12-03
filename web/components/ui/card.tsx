import { cx } from "@/lib/cx";

// A bordered surface with no shadow. Rows (components/ui/row.tsx) wear the
// same border, so a list and a card look alike.
export const Card = ({
  as: Root = "div",
  className,
  ...props
}: {
  as?: "div" | "section";
  // Layout only: margin, alignment.
  className?: string;
} & React.ComponentProps<"div">) => {
  return (
    <Root
      className={cx("rounded-lg border border-line bg-canvas", className)}
      {...props}
    />
  );
};

// The card's title line, with room for actions on the right.
export const CardHeader = ({ children }: { children: React.ReactNode }) => {
  return (
    <div className="flex items-center justify-between gap-2 border-b border-line px-4 py-2.5 font-medium">
      {children}
    </div>
  );
};

// The card's content, its parts spaced evenly.
export const CardBody = ({ children }: { children: React.ReactNode }) => {
  return <div className="flex flex-col gap-4 p-4">{children}</div>;
};

// A quiet line at the bottom.
export const CardFooter = ({ children }: { children: React.ReactNode }) => {
  return (
    <div className="border-t border-line px-4 py-2.5 text-xs text-ink-muted">
      {children}
    </div>
  );
};
