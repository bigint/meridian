import { formatValue } from "@/components/charts/format";
import { Badge } from "@/components/page";
import { EmptyRow, Table } from "@/components/ui/table";
import type { components } from "@/lib/api/schema";

type TopRow = components["schemas"]["HistoryTopRow"];

const errorShare = (r: TopRow) =>
  r.requests > 0 ? (r.errors / r.requests) * 100 : 0;

// The busiest paths of the range: requests, p95 and the share that failed.
export const BusiestPaths = ({ rows }: { rows: TopRow[] }) => {
  return (
    <div className="relative overflow-x-auto">
      <Table className="w-full">
        <thead>
          <tr>
            <th scope="col">Path</th>
            <th scope="col" className="text-end">
              Requests
            </th>
            <th scope="col" className="text-end">
              p95
            </th>
            <th scope="col" className="text-end">
              Errors
            </th>
          </tr>
        </thead>
        <tbody>
          {rows.map((r) => {
            const share = errorShare(r);
            return (
              <tr key={r.key}>
                <td className="font-mono text-xs text-ink">{r.key || "/"}</td>
                <td className="text-end">{formatValue(r.requests, "count")}</td>
                <td className="text-end">{formatValue(r.p95, "ms")}</td>
                <td className="text-end">
                  {share >= 1 ? (
                    <Badge tone="bad">{formatValue(share, "percent")}</Badge>
                  ) : (
                    formatValue(share, "percent")
                  )}
                </td>
              </tr>
            );
          })}
          {rows.length === 0 && (
            <EmptyRow columns={4}>No requests in this range.</EmptyRow>
          )}
        </tbody>
      </Table>
    </div>
  );
};
