import { Button } from "@/components/ui/button";
import { EmptyRow, Table } from "@/components/ui/table";
import { pluralize } from "@/lib/text";
import type { Row } from "./env";
import { VariableRow } from "./variable-row";

// Rows the filter hides stay in the page, so what was typed in them stays too.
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
  showAll: boolean;
  shown: ReadonlySet<number>;
  query: string;
  changed: boolean;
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
            {rows.map((row, i) => (
              <VariableRow
                key={row.key}
                row={row}
                i={i}
                open={showAll || shown.has(row.key)}
                hidden={!matches(row)}
                showAll={showAll}
                errors={errors}
                onToggle={onToggle}
                onChange={onChange}
                onRemove={onRemove}
              />
            ))}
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
