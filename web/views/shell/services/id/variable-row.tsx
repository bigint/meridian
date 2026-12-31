import { FieldErrors } from "@/components/form-errors";
import { IconButton } from "@/components/ui/icon-button";
import { cx } from "@/lib/cx";
import type { Row } from "./env";

export const VariableRow = ({
  row,
  writes,
  i,
  open,
  hidden,
  errors: refused,
  problem,
  onToggle,
  onChange,
  onRemove
}: {
  row: Row;
  writes: boolean;
  i: number;
  open: boolean;
  hidden: boolean;
  errors?: Record<string, string[]>;
  problem?: string;
  onToggle: (key: number) => void;
  onChange: (key: number, change: Partial<Row>) => void;
  onRemove: (key: number) => void;
}) => {
  const label = row.name || `variable ${i + 1}`;
  const errorKey = `vars.${row.name.trim()}`;
  const errors = problem ? { [errorKey]: [problem] } : refused;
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
          className="min-w-60 font-mono"
          placeholder="NAME"
          autoComplete="off"
          spellCheck={false}
          value={row.name}
          readOnly={!writes}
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
        <label htmlFor={`value-${row.key}`} className="sr-only">
          Value of {label}
        </label>
        {writes ? (
          <ValueField row={row} open={open} onChange={onChange} />
        ) : (
          <span
            id={`value-${row.key}`}
            className="font-mono text-ink-muted"
            role="img"
            aria-label="Hidden"
          >
            ••••
          </span>
        )}
      </td>
      <td>
        {writes && (
          <span className="flex justify-end gap-1">
            <IconButton
              icon={open ? "hide" : "show"}
              label={`${open ? "Hide" : "Show"} ${label}`}
              onClick={() => onToggle(row.key)}
            />
            <IconButton
              icon="trash"
              label={`Remove ${label}`}
              danger
              onClick={() => onRemove(row.key)}
            />
          </span>
        )}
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
      className="w-full max-w-none min-w-0 font-mono"
      autoComplete="off"
      spellCheck={false}
      value={row.value}
      onChange={(e) => onChange(row.key, { value: e.target.value })}
    />
  ) : open ? (
    // A textarea keeps the line breaks an input would drop; up to 8 rows, then it scrolls.
    <textarea
      id={`value-${row.key}`}
      className="max-h-48 w-full max-w-none min-w-0 resize-y font-mono"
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
      className="w-full max-w-none min-w-0 font-mono"
      data-tooltip="This value has several lines. Show it to edit it."
      readOnly
      value={row.value}
    />
  );
};
