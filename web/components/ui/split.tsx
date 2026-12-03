import { cx } from "@/lib/cx";

// Columns that sit side by side and wrap on narrow screens; SplitMain is
// the main one.
export const Split = ({ children }: { children: React.ReactNode }) => {
  return <div className="flex flex-wrap gap-5">{children}</div>;
};

// The split's main column, a stack of sections. With as="section" it is a
// section of its own.
export const SplitMain = ({
  as: Root = "div",
  className,
  ...props
}: {
  as?: "div" | "section";
  // Layout only: margin, alignment.
  className?: string;
} & React.HTMLAttributes<HTMLElement>) => {
  return (
    <Root
      {...props}
      className={cx(
        "flex min-w-0 grow-999 basis-140 flex-col gap-5",
        className
      )}
    />
  );
};
