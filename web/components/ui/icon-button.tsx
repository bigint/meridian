import { Icon, type IconName } from "@/components/icon";
import { cx } from "@/lib/cx";

// IconButton is a button that is only an icon: always size-8 (24px is the
// least a finger or a shaky hand can hit), size-7 in a dense table at most.
// label is required: it is the button's name and its tooltip.
export const IconButton = ({
  icon,
  label,
  dense = false,
  tone = "plain",
  className,
  ...props
}: {
  icon: IconName;
  label: string;
  dense?: boolean;
  tone?: "plain" | "danger";
  // Layout only: margin, position.
  className?: string;
} & Omit<React.ComponentProps<"button">, "children" | "aria-label">) => {
  return (
    <button
      type="button"
      {...props}
      aria-label={label}
      data-tooltip={label}
      className={cx(
        "inline-flex shrink-0 cursor-pointer items-center justify-center rounded-md border-0 bg-transparent text-ink-muted transition-colors duration-100 disabled:pointer-events-none disabled:opacity-50 icons:size-4",
        tone === "danger"
          ? "hover:bg-bad-soft hover:text-bad"
          : "hover:bg-raised hover:text-ink",
        dense ? "size-7" : "size-8",
        className
      )}
    >
      <Icon name={icon} />
    </button>
  );
};
