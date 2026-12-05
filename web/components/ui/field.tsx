import { cloneElement, isValidElement } from "react";
import { FieldErrors } from "@/components/form-errors";
import { cx } from "@/lib/cx";
import { useRouter } from "@/lib/navigation";

type Errors = Record<string, string[]>;

const label = "text-xs font-medium text-ink-muted";

const layouts = {
  stack: "flex-col",
  row: "flex-row flex-wrap items-end",
  columns: "grid grid-cols-1 @2xs:grid-cols-2 @md:grid-cols-3"
};

// Fields is a form's controls, one under another (or in a row, or in columns).
// The inputs inside need no classes: the base layer styles them.
export const Fields = ({
  layout = "stack",
  children
}: {
  layout?: keyof typeof layouts;
  children: React.ReactNode;
}) => {
  const group = (
    <div
      className={cx(layout !== "columns" && "flex", layouts[layout], "gap-4")}
    >
      {children}
    </div>
  );
  // Columns follow the width of their container, not the window: about 9rem
  // a column, as the old auto-fit grid did.
  return layout === "columns" ? (
    <div className="@container">{group}</div>
  ) : (
    group
  );
};

// Filters is a form that sits in one dense line: a filter bar, whose action
// it opens with the fields as the query, in the browser with no page load;
// or a form that sets a single value, which handles its own submit. Its
// inputs are smaller (the base layer reads data-dense).
export const Filters = ({
  align = "end",
  action,
  onSubmit,
  children
}: {
  align?: "end" | "center";
  action?: string;
  onSubmit?: React.FormEventHandler<HTMLFormElement>;
  children: React.ReactNode;
}) => {
  const look = cx(
    "flex flex-wrap gap-3",
    align === "center" ? "items-center" : "items-end"
  );
  if (action !== undefined) {
    return (
      <QueryForm action={action} className={look}>
        {children}
      </QueryForm>
    );
  }
  return (
    <form onSubmit={onSubmit} data-dense="" className={look}>
      {children}
    </form>
  );
};

// QueryForm opens action with its text fields as the query, in form order,
// as a GET form would, but in the browser with no page load.
const QueryForm = ({
  action,
  className,
  children
}: {
  action: string;
  className: string;
  children: React.ReactNode;
}) => {
  const router = useRouter();
  return (
    <form
      action={action}
      data-dense=""
      className={className}
      onSubmit={(event) => {
        event.preventDefault();
        const query = new URLSearchParams();
        for (const [name, value] of new FormData(event.currentTarget)) {
          if (typeof value === "string") query.append(name, value);
        }
        const text = query.toString();
        router.push(text ? `${action}?${text}` : action);
      }}
    >
      {children}
    </form>
  );
};

// Hint is quiet help text under a control, or under a group of them. Field
// gives it an id and ties it to its control, so a screen reader reads it
// with the control.
export const Hint = ({
  id,
  children
}: {
  id?: string;
  children: React.ReactNode;
}) => {
  return (
    <p id={id} className="text-xs text-ink-muted">
      {children}
    </p>
  );
};

// Field is a label, a control, a hint and its errors. name is the key in
// errors and, unless htmlFor says otherwise, the id of the control.
export const Field = ({
  label: text,
  hint,
  name,
  htmlFor,
  errors,
  className,
  children
}: {
  label: React.ReactNode;
  hint?: React.ReactNode;
  name: string;
  htmlFor?: string;
  errors?: Errors;
  // Layout only: margin, alignment.
  className?: string;
  children: React.ReactNode;
}) => {
  const errorId = `${htmlFor ?? name}-error`;
  const hintId = `${htmlFor ?? name}-hint`;
  const failing = Boolean(errors?.[name]?.length);
  // A single plain input, select or textarea gets its hint and its errors
  // tied to it, so a screen reader reads them with the control.
  const plain =
    isValidElement<Record<string, unknown>>(children) &&
    typeof children.type === "string";
  const control =
    plain && (hint || failing)
      ? cloneElement(children, {
          "aria-invalid": failing
            ? (children.props["aria-invalid"] ?? true)
            : children.props["aria-invalid"],
          "aria-describedby":
            cx(
              children.props["aria-describedby"] as string | undefined,
              hint ? hintId : null,
              failing && errorId
            ) || undefined
        })
      : children;
  return (
    <div className={cx("flex flex-col gap-1", className)}>
      <label htmlFor={htmlFor ?? name} className={label}>
        {text}
      </label>
      {control}
      {hint && <Hint id={hintId}>{hint}</Hint>}
      <FieldErrors errors={errors} name={name} id={errorId} />
    </div>
  );
};

// Check is a checkbox or radio with its text, which may run to several lines.
export const Check = ({
  align = "start",
  children
}: {
  align?: "start" | "center";
  children: React.ReactNode;
}) => {
  return (
    // biome-ignore lint/a11y/noLabelWithoutControl: children carry the checkbox or radio this label wraps
    <label
      className={cx(
        "flex gap-2 text-sm",
        align === "center" ? "items-center" : "items-start"
      )}
    >
      {children}
    </label>
  );
};
