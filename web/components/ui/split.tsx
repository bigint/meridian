import { cx } from "@/lib/cx";

// Columns that sit side by side and wrap on narrow screens; SplitMain is
// the main one.
export const Split = ({ children }: { children: React.ReactNode }) => {
  return <div className="flex flex-wrap gap-5">{children}</div>;
};

// The split's main column, a stack of sections.
export const SplitMain = ({
  className,
  ...props
}: {
  // Layout only: margin, alignment.
  className?: string;
} & React.HTMLAttributes<HTMLDivElement>) => {
  return (
    <div
      {...props}
      className={cx(
        "flex min-w-0 grow-999 basis-140 flex-col gap-5",
        className
      )}
    />
  );
};
