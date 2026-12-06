import { cx } from "@/lib/cx";

// Terms and their values: <dt> and <dd> pairs, the terms as wide as the
// longest of them.
export const Facts = ({
  className,
  ...props
}: {
  // Layout only: margin.
  className?: string;
} & React.ComponentProps<"dl">) => {
  return (
    <dl
      className={cx(
        "grid grid-cols-facts gap-x-6 gap-y-2 text-sm terms:text-ink-muted defs:min-w-0 defs:wrap-anywhere",
        className
      )}
      {...props}
    />
  );
};
