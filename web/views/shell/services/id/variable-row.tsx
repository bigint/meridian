import { FieldErrors } from "@/components/form-errors";
import { Button } from "@/components/ui/button";
import { cx } from "@/lib/cx";
import type { Row } from "./env";

export const VariableRow = ({
  row,
  i,
  open,
  hidden,
  showAll,
  errors,
  onToggle,
  onChange,
  onRemove
}: {
  row: Row;
  i: number;
  open: boolean;
  hidden: boolean;
  showAll: boolean;
  errors?: Record<string, string[]>;
  onToggle: (key: number) => void;
  onChange: (key: number, change: Partial<Row>) => void;
  onRemove: (key: number) => void;
}) => {
  const label = row.name || `variable ${i + 1}`;
  const errorKey = `vars.${row.name.trim()}`;
  const failing = Boolean(errors?.[errorKey]?.length);
  return (
    <tr className={cx(hidden && "hidden")}>
      <td>
        <label htmlFor={`name-${row.key}`} className="sr-only">
          Name {i + 1}
        </label>
        <input
          type="text"
          id={`name-${row.key}`}
          className="min-w-48 font-mono font-semibold"
          placeholder="NAME"
          autoComplete="off"
          spellCheck={false}
          value={row.name}
          aria-invalid={failing || undefined}
          aria-describedby={failing ? `name-${row.key}-error` : undefined}
          onChange={(e) => onChange(row.key, { name: e.target.value })}
        />
        <FieldErrors
          errors={errors}
          name={errorKey}
          id={`name-${row.key}-error`}
        />
      </td>
      <td>
        <div className="flex items-center gap-1.5">
          <Button
            type="button"
            variant="plain"
            size="small"
            aria-label={`${open ? "Hide" : "Show"} ${label}`}
            pressed={open}
            disabled={showAll}
            onClick={() => onToggle(row.key)}
          >
            {open ? "Hide" : "Show"}
          </Button>
          <label htmlFor={`value-${row.key}`} className="sr-only">
            Value of {label}
          </label>
          <ValueField row={row} open={open} onChange={onChange} />
        </div>
      </td>
      <td className="text-end">
        <Button
          type="button"
          variant="plain-danger"
          size="small"
          aria-label={`Remove ${label}`}
          onClick={() => onRemove(row.key)}
        >
          Remove
        </Button>
      </td>
    </tr>
  );
};

const ValueField = ({
  row,
  open,
  onChange
}: {
  row: Row;
  open: boolean;
  onChange: (key: number, change: Partial<Row>) => void;
}) => {
  return !(row.tall || row.value.includes("\n")) ? (
    <input
      type={open ? "text" : "password"}
      id={`value-${row.key}`}
      className="max-w-none min-w-0 flex-1 font-mono"
      autoComplete="off"
      spellCheck={false}
      value={row.value}
      onChange={(e) => onChange(row.key, { value: e.target.value })}
    />
  ) : open ? (
    // A textarea keeps the line breaks an input would drop; up to 8 rows, then it scrolls.
    <textarea
      id={`value-${row.key}`}
      className="max-h-48 max-w-none min-w-0 flex-1 resize-y font-mono"
      rows={Math.min(8, row.value.split("\n").length)}
      autoComplete="off"
      spellCheck={false}
      value={row.value}
      onChange={(e) => onChange(row.key, { value: e.target.value })}
    />
  ) : (
    // Masked and read-only while hidden: a one-line field would drop its line breaks.
    <input
      type="password"
      id={`value-${row.key}`}
      className="max-w-none min-w-0 flex-1 font-mono"
      data-tooltip="This value has several lines. Show it to edit it."
      readOnly
      value={row.value}
    />
  );
};
