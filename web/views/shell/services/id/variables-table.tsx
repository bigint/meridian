import { FieldErrors } from "@/components/form-errors";
import { Button } from "@/components/ui/button";
import { EmptyRow, Table } from "@/components/ui/table";
import { cx } from "@/lib/cx";
import { pluralize } from "@/lib/text";
import type { Row } from "./env";

// The Variables tab's table: a name and a value a row, each value hidden
// until shown. Rows the filter leaves out stay in the page, hidden, so what
// was typed in them stays too.
export const VariablesTable = ({
  rows,
  showAll,
  shown,
  query,
  changed,
  errors,
  onToggle,
  onChange,
  onRemove,
  onClearQuery
}: {
  rows: Row[];
  // Every value shown (the Show values button).
  showAll: boolean;
  // The rows shown one by one, by key.
  shown: ReadonlySet<number>;
  // The name filter, as typed.
  query: string;
  // Whether the variables changed since the last deploy.
  changed: boolean;
  // The API's errors: a name's under vars.<name>.
  errors?: Record<string, string[]>;
  onToggle: (key: number) => void;
  onChange: (key: number, change: Partial<Row>) => void;
  onRemove: (key: number) => void;
  onClearQuery: () => void;
}) => {
  const needle = query.trim().toLowerCase();
  const matches = (row: Row) =>
    needle === "" || row.name.toLowerCase().includes(needle);
  const count = rows.filter((r) => r.name.trim() !== "").length;
  return (
    <div className="rounded-card border border-line bg-canvas">
      <div className="relative overflow-x-auto">
        <Table className="w-full">
          <thead>
            <tr>
              <th scope="col">Name</th>
              <th scope="col" className="w-full">
                Value
              </th>
              <th scope="col" className="text-end">
                <span className="sr-only">Actions</span>
              </th>
            </tr>
          </thead>
          <tbody>
            {rows.map((row, i) => {
              const open = showAll || shown.has(row.key);
              const label = row.name || `variable ${i + 1}`;
              const errorKey = `vars.${row.name.trim()}`;
              const failing = Boolean(errors?.[errorKey]?.length);
              return (
                <tr key={row.key} className={cx(!matches(row) && "hidden")}>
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
                      aria-describedby={
                        failing ? `name-${row.key}-error` : undefined
                      }
                      onChange={(e) =>
                        onChange(row.key, { name: e.target.value })
                      }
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
                      {!(row.tall || row.value.includes("\n")) ? (
                        <input
                          type={open ? "text" : "password"}
                          id={`value-${row.key}`}
                          className="max-w-none min-w-0 flex-1 font-mono"
                          autoComplete="off"
                          spellCheck={false}
                          value={row.value}
                          onChange={(e) =>
                            onChange(row.key, { value: e.target.value })
                          }
                        />
                      ) : open ? (
                        // An input would drop the line breaks; a textarea
                        // keeps them. As many rows as the value has lines,
                        // up to 8, then it scrolls.
                        <textarea
                          id={`value-${row.key}`}
                          className="max-h-48 max-w-none min-w-0 flex-1 resize-y font-mono"
                          rows={Math.min(8, row.value.split("\n").length)}
                          autoComplete="off"
                          spellCheck={false}
                          value={row.value}
                          onChange={(e) =>
                            onChange(row.key, { value: e.target.value })
                          }
                        />
                      ) : (
                        // Hidden, it is masked as the others are, and
                        // read-only: typing into a one-line field would drop
                        // its line breaks. Show it to edit.
                        <input
                          type="password"
                          id={`value-${row.key}`}
                          className="max-w-none min-w-0 flex-1 font-mono"
                          data-tooltip="This value has several lines. Show it to edit it."
                          readOnly
                          value={row.value}
                        />
                      )}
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
            })}
            {needle !== "" && !rows.some(matches) && (
              <EmptyRow columns={3}>
                <span className="inline-flex flex-wrap items-center justify-center gap-2">
                  No variables match &quot;{query.trim()}&quot;.
                  <Button
                    type="button"
                    variant="plain"
                    size="small"
                    onClick={onClearQuery}
                  >
                    Clear filter
                  </Button>
                </span>
              </EmptyRow>
            )}
          </tbody>
        </Table>
      </div>
      <div className="flex flex-col gap-1 border-t border-line px-4 py-2.5 text-xs text-ink-muted">
        <span>
          {pluralize(count, "variable")}
          {changed && " · changed since the last deploy"}
        </span>
        <span>
          Meridian also sets <span className="font-mono">PORT</span>,{" "}
          <span className="font-mono">MERIDIAN_SERVICE_NAME</span>,{" "}
          <span className="font-mono">MERIDIAN_PROJECT_NAME</span>,{" "}
          <span className="font-mono">MERIDIAN_PRIVATE_DOMAIN</span>,{" "}
          <span className="font-mono">MERIDIAN_NODE_NAME</span>, for a built
          service <span className="font-mono">MERIDIAN_GIT_COMMIT_SHA</span>{" "}
          and, with a domain,{" "}
          <span className="font-mono">MERIDIAN_PUBLIC_DOMAIN</span>.
        </span>
      </div>
    </div>
  );
};
