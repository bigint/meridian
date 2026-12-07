import { cx } from "@/lib/cx";

export const Split = ({ children }: { children: React.ReactNode }) => {
  return <div className="flex flex-wrap gap-5">{children}</div>;
};

export const SplitMain = ({
  className,
  ...props
}: {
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
