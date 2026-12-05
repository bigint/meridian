import { cx } from "@/lib/cx";

// A row: something leading, a body and something trailing, as a list item.
export const Row = ({
  align = "center",
  className,
  children,
  ...props
}: {
  align?: "center" | "start";
  // Layout only: margin.
  className?: string;
} & React.HTMLAttributes<HTMLLIElement>) => {
  return (
    <li
      className={cx(
        "flex gap-3 border-b border-line px-4 py-3 last:border-b-0",
        align === "center" ? "items-center" : "items-start",
        className
      )}
      {...props}
    >
      {children}
    </li>
  );
};
