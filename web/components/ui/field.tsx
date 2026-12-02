import { FieldErrors } from "@/components/form-errors"
import { cx } from "@/lib/cx"

type Errors = Record<string, string[]>

const label = "text-xs font-medium text-ink-muted"

const layouts = {
  stack: "flex-col",
  row: "flex-row flex-wrap items-end",
  columns: "grid grid-cols-1 md:grid-cols-3",
}

// Fields is a form's controls, one under another (or in a row, or in columns).
// The inputs inside need no classes: the base layer styles them.
export function Fields({
  layout = "stack",
  className,
  children,
}: {
  layout?: keyof typeof layouts
  // Layout only: margin, alignment.
  className?: string
  children: React.ReactNode
}) {
  return (
    <div
      className={cx(
        layout !== "columns" && "flex",
        layouts[layout],
        "gap-4",
        className,
      )}
    >
      {children}
    </div>
  )
}

// Filters is a form that sits in one dense line: a filter bar, or a form that
// sets a single value. Its inputs are smaller (the base layer reads data-dense).
export function Filters({ className, ...props }: React.ComponentProps<"form">) {
  return (
    <form
      data-dense=""
      className={cx("flex flex-wrap items-end gap-3", className)}
      {...props}
    />
  )
}

// Hint is quiet help text under a control, or under a group of them.
export function Hint({ children }: { children: React.ReactNode }) {
  return <p className="text-xs text-ink-muted">{children}</p>
}

// Field is a label, a control, a hint and its errors. name is the key in
// errors and, unless htmlFor says otherwise, the id of the control. A group of
// controls (radios) is a fieldset: the label becomes its legend.
export function Field({
  label: text,
  hint,
  name,
  htmlFor,
  errors,
  as = "div",
  className,
  children,
}: {
  label: React.ReactNode
  hint?: React.ReactNode
  name: string
  htmlFor?: string
  errors?: Errors
  as?: "div" | "fieldset"
  // Layout only: margin, alignment.
  className?: string
  children: React.ReactNode
}) {
  const Root = as
  return (
    <Root className={cx("flex flex-col gap-1", className)}>
      {as === "fieldset" ? (
        <legend className={label}>{text}</legend>
      ) : (
        <label htmlFor={htmlFor ?? name} className={label}>
          {text}
        </label>
      )}
      {children}
      {hint && <Hint>{hint}</Hint>}
      <FieldErrors errors={errors} name={name} />
    </Root>
  )
}

// Check is a checkbox or radio with its text, which may run to several lines.
export function Check({
  className,
  children,
}: {
  // Layout only: margin, alignment.
  className?: string
  children: React.ReactNode
}) {
  return (
    <label className={cx("flex items-start gap-2 text-sm", className)}>
      {children}
    </label>
  )
}
