import { Link } from "@/components/link";
import { cx } from "@/lib/cx";

type ButtonVariant =
  | "default"
  | "primary"
  | "danger"
  | "plain"
  | "plain-danger";
type ButtonSize = "default" | "small" | "icon";

// Every utility lives in exactly one map, so two classes never fight over a
// property. Hover and disabled sit with the variant that owns the colour.
// Every filled variant is a solid block to its edge, so buttons of one size
// look one size side by side: a body in the page's own colour shows only
// its border and reads smaller than a primary beside it.
const variants: Record<ButtonVariant, string> = {
  default: "border-line-strong bg-surface text-ink hover:bg-raised",
  primary:
    "border-transparent bg-accent text-accent-ink hover:bg-accent-strong",
  danger: "border-line-strong bg-surface text-bad hover:bg-bad-soft",
  plain:
    "border-transparent bg-transparent text-ink-muted hover:bg-raised hover:text-ink",
  "plain-danger":
    "border-transparent bg-transparent text-ink-muted hover:bg-bad-soft hover:text-bad"
};

const sizes: Record<ButtonSize, string> = {
  default: "h-8 gap-1.5 px-3 text-sm",
  small: "h-7 gap-1 px-2.5 text-xs",
  icon: "size-8 gap-1.5 p-0 text-sm"
};

// A toggle button (aria-pressed) lights up while it is on. Its variants come
// after the variant's own colours and hover, so on beats both.
const pressedLook =
  "aria-pressed:border-accent/40 aria-pressed:bg-accent-soft aria-pressed:text-accent-strong";

// buttonClass is a button's look, for an element that is not a <button> or a
// Link: a <label>, a <summary> or a plain <a>.
export const buttonClass = (
  variant: ButtonVariant = "default",
  size: ButtonSize = "default",
  block = false,
  toggle = false
): string => {
  return cx(
    "inline-flex cursor-pointer items-center justify-center rounded-md border font-medium whitespace-nowrap transition-colors duration-100 disabled:pointer-events-none disabled:opacity-50 icons:size-4",
    variants[variant],
    sizes[size],
    block && "w-full",
    toggle && pressedLook
  );
};

type Look = {
  variant?: ButtonVariant;
  size?: ButtonSize;
  block?: boolean;
  // Layout only: margin, alignment, position.
  className?: string;
};

export type ButtonProps = Look & {
  // A toggle: on or off, as aria-pressed, lit while on.
  pressed?: boolean;
} & Omit<React.ComponentProps<"button">, "aria-pressed">;

export const Button = ({
  variant,
  size,
  block,
  pressed,
  className,
  ...props
}: ButtonProps) => {
  return (
    <button
      {...props}
      aria-pressed={pressed}
      className={cx(
        buttonClass(variant, size, block, pressed !== undefined),
        className
      )}
    />
  );
};

type ButtonLinkProps = Look & React.ComponentProps<typeof Link>;

export const ButtonLink = ({
  variant,
  size,
  block,
  className,
  ...props
}: ButtonLinkProps) => {
  return (
    <Link
      className={cx(buttonClass(variant, size, block), className)}
      {...props}
    />
  );
};
