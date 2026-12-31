import { Button } from "@/components/ui/button";
import { EmptyRow, Table, TableWrap } from "@/components/ui/table";
import type { ServiceDetail } from "@/lib/api/types";
import { pluralize } from "@/lib/text";
import type { Row } from "./env";
import { MeridianRows, meridianVars } from "./meridian-rows";
import { VariableRow } from "./variable-row";

// Rows the filter hides stay in the page, so what was typed in them stays too.
export const VariablesTable = ({
  service,
  writes,
  rows,
  shown,
  query,
  errors,
  problems,
  onToggle,
  onChange,
  onRemove,
  onClearQuery
}: {
  service: ServiceDetail;
  writes: boolean;
  rows: Row[];
  shown: ReadonlySet<number>;
  query: string;
  errors?: Record<string, string[]>;
  problems: ReadonlyMap<number, string>;
  onToggle: (key: number) => void;
  onChange: (key: number, change: Partial<Row>) => void;
  onRemove: (key: number) => void;
  onClearQuery: () => void;
}) => {
  const needle = query.trim().toLowerCase();
  const matches = (name: string) =>
    needle === "" || name.toLowerCase().includes(needle);
  const count = rows.filter((r) => r.name.trim() !== "").length;
  return (
    <div className="rounded-card border border-line bg-canvas">
      <TableWrap flush>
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
                writes={writes}
                i={i}
                open={shown.has(row.key)}
                hidden={!matches(row.name)}
                errors={errors}
                problem={problems.get(row.key)}
                onToggle={onToggle}
                onChange={onChange}
                onRemove={onRemove}
              />
            ))}
            <MeridianRows service={service} matches={matches} />
            {needle !== "" &&
              ![
                ...rows.map((r) => r.name),
                ...meridianVars(service).map(([name]) => name)
              ].some(matches) && (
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
      </TableWrap>
      <div className="flex flex-col gap-1 border-t border-line px-4 py-2.5 text-xs text-ink-muted">
        <span>
          {pluralize(count, "variable")}
          {service.variables_changed && " · changed since the last deploy"}
        </span>
      </div>
    </div>
  );
};
