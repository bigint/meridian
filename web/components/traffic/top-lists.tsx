import type { UseQueryResult } from "@tanstack/react-query";
import type { ReactNode } from "react";
import { formatValue, type Range } from "@/components/charts/format";
import { HistoryState } from "@/components/charts/history-state";
import { Meter } from "@/components/charts/meter";
import { Flag } from "@/components/flag";
import { Link } from "@/components/link";
import { Badge } from "@/components/page";
import { windowOf } from "@/components/service/window";
import { EmptyRow, Table, TableWrap } from "@/components/ui/table";
import { statusTone } from "@/components/ui/tone";
import type { HistoryTop, HistoryTopRow } from "@/lib/api/types";
import { countryName } from "@/lib/country";
import { asId } from "@/lib/uuid";
import { Panel } from "./panel";

type TopProps = {
  read: UseQueryResult<HistoryTop>;
  total: number | null;
  range: Range;
};

const Share = ({ value, total }: { value: number; total: number }) => {
  const share = total > 0 ? value / total : 0;
  return (
    <div className="flex items-center gap-2">
      <Meter value={value} max={total} className="min-w-16 flex-1" />
      <span className="w-10 text-end text-xs text-ink-muted">
        {formatValue(share * 100, "percent")}
      </span>
    </div>
  );
};

const TopList = ({
  read,
  total,
  range,
  title,
  note,
  head,
  cell,
  p95 = false
}: TopProps & {
  title: string;
  note: string;
  head: string;
  cell: (r: HistoryTopRow) => ReactNode;
  p95?: boolean;
}) => {
  const window = windowOf(range, read.data);
  return (
    <Panel title={title} note={`${note} · ${window.label}`} window={window}>
      <HistoryState query={read}>
        {(top) => {
          const listed = top.rows.reduce((n, r) => n + r.requests, 0);
          const all = Math.max(total ?? listed, listed);
          const others = all - listed;
          return (
            <TableWrap>
              <Table>
                <thead>
                  <tr>
                    <th scope="col">{head}</th>
                    <th scope="col" className="text-end">
                      Requests
                    </th>
                    {p95 && (
                      <th scope="col" className="text-end">
                        p95
                      </th>
                    )}
                    <th scope="col" className="w-2/5">
                      Share
                    </th>
                  </tr>
                </thead>
                <tbody>
                  {top.rows.length === 0 && (
                    <EmptyRow columns={p95 ? 4 : 3}>
                      No requests in this range.
                    </EmptyRow>
                  )}
                  {top.rows.map((r) => (
                    <tr key={r.key}>
                      <td>{cell(r)}</td>
                      <td className="text-end">
                        {formatValue(r.requests, "count")}
                      </td>
                      {p95 && (
                        <td className="text-end">{formatValue(r.p95, "ms")}</td>
                      )}
                      <td>
                        <Share value={r.requests} total={all} />
                      </td>
                    </tr>
                  ))}
                  {!p95 && others > 0 && (
                    <tr>
                      <td className="text-ink-muted">Others</td>
                      <td className="text-end">
                        {formatValue(others, "count")}
                      </td>
                      <td>
                        <Share value={others} total={all} />
                      </td>
                    </tr>
                  )}
                </tbody>
              </Table>
            </TableWrap>
          );
        }}
      </HistoryState>
    </Panel>
  );
};

export const TopServices = (props: TopProps) => (
  <TopList
    {...props}
    title="Top services"
    note="by requests"
    head="Service"
    cell={(r) => {
      const id = asId(r.key);
      return id ? <Link href={`/services/${id}`}>{r.label}</Link> : r.label;
    }}
  />
);

export const TopCountries = (props: TopProps) => (
  <TopList
    {...props}
    title="Top countries"
    note="from cf-ipcountry"
    head="Country"
    cell={(r) => (
      <span className="inline-flex items-center gap-1.5">
        <Flag code={r.key} />
        {countryName(r.key)}
        {r.key !== "" && (
          <span className="font-mono text-xs text-ink-muted">{r.key}</span>
        )}
      </span>
    )}
  />
);

export const TopStatuses = (props: TopProps) => (
  <TopList
    {...props}
    title="Top statuses"
    note="by requests"
    head="Status"
    cell={(r) => (
      <Badge tone={statusTone(Number(r.key))} mono>
        {r.key}
      </Badge>
    )}
    p95
  />
);
