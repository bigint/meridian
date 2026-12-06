import type { UseQueryResult } from "@tanstack/react-query";
import { formatValue, type Range } from "@/components/charts/format";
import { HistoryState } from "@/components/charts/history-state";
import { Meter } from "@/components/charts/meter";
import { Flag } from "@/components/flag";
import { Link } from "@/components/link";
import { Badge } from "@/components/page";
import { windowOf } from "@/components/service/window";
import { EmptyRow, Table, TableWrap } from "@/components/ui/table";
import type { components } from "@/lib/api/schema";
import { countryName } from "@/lib/country";
import { asId } from "@/lib/uuid";
import { Panel } from "./panel";
import { statusTone } from "./requests";

type Top = components["schemas"]["HistoryTop"];
type TopRead = UseQueryResult<Top>;

// The share column: a meter and the percentage.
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

// Services by requests, the rest of the range's total as "others".
export const TopServices = ({
  read,
  total,
  range
}: {
  read: TopRead;
  // Every request in the range, from the summary.
  total: number | null;
  range: Range;
}) => {
  const window = windowOf(range, read.data);
  return (
    <Panel
      title="Top services"
      note={`by requests · ${window.label}`}
      window={window}
    >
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
                    <th scope="col">Service</th>
                    <th scope="col" className="text-end">
                      Requests
                    </th>
                    <th scope="col" className="w-2/5">
                      Share
                    </th>
                  </tr>
                </thead>
                <tbody>
                  {top.rows.length === 0 && (
                    <EmptyRow columns={3}>No requests in this range.</EmptyRow>
                  )}
                  {top.rows.map((r) => {
                    const id = asId(r.key);
                    return (
                      <tr key={r.key}>
                        <td>
                          {id ? (
                            <Link href={`/services/${id}`}>{r.label}</Link>
                          ) : (
                            r.label
                          )}
                        </td>
                        <td className="text-end">
                          {formatValue(r.requests, "count")}
                        </td>
                        <td>
                          <Share value={r.requests} total={all} />
                        </td>
                      </tr>
                    );
                  })}
                  {others > 0 && (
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

// Countries by requests, the rest of the range's total as "others".
export const TopCountries = ({
  read,
  total,
  range
}: {
  read: TopRead;
  // Every request in the range, from the summary.
  total: number | null;
  range: Range;
}) => {
  const window = windowOf(range, read.data);
  return (
    <Panel
      title="Top countries"
      note={`from cf-ipcountry · ${window.label}`}
      window={window}
    >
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
                    <th scope="col">Country</th>
                    <th scope="col" className="text-end">
                      Requests
                    </th>
                    <th scope="col" className="w-2/5">
                      Share
                    </th>
                  </tr>
                </thead>
                <tbody>
                  {top.rows.length === 0 && (
                    <EmptyRow columns={3}>No requests in this range.</EmptyRow>
                  )}
                  {top.rows.map((r) => (
                    <tr key={r.key}>
                      <td>
                        <span className="inline-flex items-center gap-1.5">
                          <Flag code={r.key} />
                          {countryName(r.key)}
                          {r.key !== "" && (
                            <span className="font-mono text-xs text-ink-muted">
                              {r.key}
                            </span>
                          )}
                        </span>
                      </td>
                      <td className="text-end">
                        {formatValue(r.requests, "count")}
                      </td>
                      <td>
                        <Share value={r.requests} total={all} />
                      </td>
                    </tr>
                  ))}
                  {others > 0 && (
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

export const TopStatuses = ({
  read,
  total,
  range
}: {
  read: TopRead;
  total: number | null;
  range: Range;
}) => {
  const window = windowOf(range, read.data);
  return (
    <Panel
      title="Top statuses"
      note={`by requests · ${window.label}`}
      window={window}
    >
      <HistoryState query={read}>
        {(top) => {
          const listed = top.rows.reduce((n, r) => n + r.requests, 0);
          const all = Math.max(total ?? listed, listed);
          return (
            <TableWrap>
              <Table>
                <thead>
                  <tr>
                    <th scope="col">Status</th>
                    <th scope="col" className="text-end">
                      Requests
                    </th>
                    <th scope="col" className="text-end">
                      p95
                    </th>
                    <th scope="col" className="w-2/5">
                      Share
                    </th>
                  </tr>
                </thead>
                <tbody>
                  {top.rows.length === 0 && (
                    <EmptyRow columns={4}>No requests in this range.</EmptyRow>
                  )}
                  {top.rows.map((r) => (
                    <tr key={r.key}>
                      <td>
                        <Badge tone={statusTone(Number(r.key))} mono>
                          {r.key}
                        </Badge>
                      </td>
                      <td className="text-end">
                        {formatValue(r.requests, "count")}
                      </td>
                      <td className="text-end">{formatValue(r.p95, "ms")}</td>
                      <td>
                        <Share value={r.requests} total={all} />
                      </td>
                    </tr>
                  ))}
                </tbody>
              </Table>
            </TableWrap>
          );
        }}
      </HistoryState>
    </Panel>
  );
};
