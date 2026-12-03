import { cx } from "@/lib/cx";

// A row: something leading, a body and something trailing. It is a list
// item, or with as="div" a block of its own.
export const Row = ({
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
} & React.HTMLAttributes<HTMLElement>) => {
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
};
