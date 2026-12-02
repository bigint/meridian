import Link from "next/link"
import { cx } from "@/lib/cx"

export type ButtonVariant =
  "default" | "primary" | "danger" | "plain" | "plain-danger"
export type ButtonSize = "default" | "small" | "icon"

// Every utility lives in exactly one map, so two classes never fight over a
// property. Hover and disabled sit with the variant that owns the colour.
const variants: Record<ButtonVariant, string> = {
  default: "border-line bg-canvas text-ink hover:bg-raised",
  primary:
    "border-transparent bg-accent text-accent-ink hover:bg-accent-strong",
  danger: "border-line bg-canvas text-bad hover:bg-bad-soft",
  plain:
    "border-transparent bg-transparent text-ink-muted hover:bg-raised hover:text-ink",
  "plain-danger":
    "border-transparent bg-transparent text-ink-muted hover:bg-bad-soft hover:text-bad",
}

const sizes: Record<ButtonSize, string> = {
  default: "h-8 gap-1.5 px-3 text-sm",
  small: "h-7 gap-1 px-2.5 text-xs",
  icon: "size-8 gap-1.5 p-0 text-sm",
}

// buttonClass is a button's look, for an element that is not a <button> or a
// next/link: a <label>, a <summary> or a plain <a>.
export function buttonClass(
  variant: ButtonVariant = "default",
  size: ButtonSize = "default",
  block = false,
): string {
  return cx(
    "inline-flex cursor-pointer items-center justify-center rounded-md border font-medium whitespace-nowrap transition-colors duration-100 disabled:pointer-events-none disabled:opacity-50 icons:size-4",
    variants[variant],
    sizes[size],
    block && "w-full",
  )
}

type Look = {
  variant?: ButtonVariant
  size?: ButtonSize
  block?: boolean
  // Layout only: margin, alignment, position.
  className?: string
}

export type ButtonProps = Look & React.ComponentProps<"button">

export function Button({
  variant,
  size,
  block,
  className,
  ...props
}: ButtonProps) {
  return (
    <button
      className={cx(buttonClass(variant, size, block), className)}
      {...props}
    />
  )
}

export type ButtonLinkProps = Look & React.ComponentProps<typeof Link>

export function ButtonLink({
  variant,
  size,
  block,
  className,
  ...props
}: ButtonLinkProps) {
  return (
    <Link
      className={cx(buttonClass(variant, size, block), className)}
      {...props}
    />
  )
}
