import { memo, useRef } from "react";
import { formatValue } from "@/components/charts/format";
import { Flag } from "@/components/flag";
import { Icon } from "@/components/icon";
import { Link } from "@/components/link";
import { Badge } from "@/components/page";
import { Button } from "@/components/ui/button";
import { EmptyRow, Table, TableWrap } from "@/components/ui/table";
import { Truncate } from "@/components/ui/text";
import { SpacerRow, useVirtualRows } from "@/components/ui/virtual";
import {
  cloudflareLocation,
  cloudflareName,
  rayLocation
} from "@/lib/cloudflare-locations";
import type { OlderState } from "@/lib/logs/tail";
import { clockSeconds } from "@/lib/time";
import { type Request, statusTone } from "./requests";

const COLUMNS = 8;
const ROW = 37; // px a row takes before it is measured

// The Cloudflare location that took a request, from its ray: its flag and
// name (cf-lhr), its city as a tooltip. Nothing for a request that came past none.
const Edge = ({ ray }: { ray: string }) => {
  const code = rayLocation(ray);
  if (!code) return null;
  const place = cloudflareLocation(code);
  return (
    <span className="inline-flex items-center gap-1.5" title={place?.city}>
      {place && <Flag code={place.country} />}
      {cloudflareName(code)}
    </span>
  );
};

// One request. Memoised: a row is the same object until its request
// changes, so a new batch draws only the rows it brought. index is its place
// in the list, for the table to measure it by.
const RequestRow = memo(
  ({
    r,
    name,
    country,
    index,
    measure
  }: {
    r: Request;
    name: string;
    // The serving server's country, for its flag; "" when unknown.
    country: string;
    index: number;
    measure: (el: HTMLElement | null) => void;
  }) => {
    return (
      <tr ref={measure} data-index={index}>
        <td className="whitespace-nowrap">{clockSeconds(r.at)}</td>
        <td className="text-end">
          <Badge tone={statusTone(r.status)} mono>
            {r.status}
          </Badge>
        </td>
        <td>{r.method}</td>
        <td>
          <Truncate text={`${r.host}${r.path}`} />
        </td>
        <td className="text-end whitespace-nowrap">
          {formatValue(r.took, "ms")}
        </td>
        <td className="truncate">
          {r.serviceId != null ? (
            <Link href={`/services/${r.serviceId}`}>{name}</Link>
          ) : (
            name
          )}
        </td>
        <td className="truncate">
          <span className="inline-flex items-center gap-1.5">
            {country && <Flag code={country} />}
            {r.server}
          </span>
        </td>
        <td className="truncate">
          <Edge ray={r.ray} />
        </td>
      </tr>
    );
  }
);
RequestRow.displayName = "RequestRow";

// The requests, newest first, and below them where the stored pages stand:
// loading, Load older, the oldest kept, or what went wrong. Only the rows
// in view are drawn; the columns are fixed, so they hold their width
// whichever rows are.
export const RequestsTable = ({
  shown,
  any,
  nameOf,
  countryOf,
  loading,
  older,
  failed,
  problem
}: {
  shown: readonly Request[];
  // There are rows, before the filters.
  any: boolean;
  nameOf: (r: Request) => string;
  // A server's country by its name, for the Served by flag.
  countryOf: (server: string) => string;
  // The first stored page is on its way.
  loading: boolean;
  // Older stored pages: whether there are more, whether the oldest rows
  // were let go, and where a read of them stands.
  older: { more: boolean; cut: boolean; state: OlderState; load: () => void };
  // The first stored page failed for another reason than the two below.
  failed: boolean;
  // A 422's own sentence.
  problem: string | null;
}) => {
  const scroller = useRef<HTMLDivElement>(null);
  const list = useVirtualRows({
    rows: shown,
    keyOf: (r) => r.key,
    scroller,
    estimate: ROW,
    newest: "start"
  });
  return (
    <TableWrap>
      <div
        ref={scroller}
        className="max-h-160 overflow-y-auto [overflow-anchor:none]"
      >
        <Table
          className="w-full min-w-240 table-fixed"
          aria-label="Requests, newest first"
        >
          <thead className="sticky top-0 z-10">
            <tr>
              <th scope="col" className="w-28">
                Time (UTC)
              </th>
              <th scope="col" className="w-18 text-end">
                Code
              </th>
              <th scope="col" className="w-22">
                Method
              </th>
              <th scope="col">Host and path</th>
              <th scope="col" className="w-24 text-end">
                Took
              </th>
              <th scope="col" className="w-36">
                Service
              </th>
              <th scope="col" className="w-44">
                Served by
              </th>
              <th scope="col" className="w-24">
                Cloudflare
              </th>
            </tr>
          </thead>
          <tbody className="font-mono text-xs">
            {shown.length === 0 && !loading && (
              <EmptyRow columns={COLUMNS}>
                {any
                  ? "No requests match."
                  : "No requests yet. Each one any service serves shows up here, with the server that answered."}
              </EmptyRow>
            )}
            <SpacerRow
              ref={list.start}
              height={list.before}
              columns={COLUMNS}
            />
            {list.items.map((item) => {
              const r = shown[item.index];
              if (!r) return null;
              return (
                <RequestRow
                  key={item.key}
                  r={r}
                  name={nameOf(r)}
                  country={countryOf(r.server)}
                  index={item.index}
                  measure={list.measure}
                />
              );
            })}
            <SpacerRow height={list.after} columns={COLUMNS} />
            {(loading || older.state === "loading") && (
              <tr>
                <td colSpan={COLUMNS} className="text-center">
                  <span
                    className="inline-flex items-center gap-2 py-1 text-ink-faint"
                    role="status"
                  >
                    <Icon name="spinner" className="motion-safe:animate-spin" />
                    Loading older requests
                  </span>
                </td>
              </tr>
            )}
            {older.more && older.state === "idle" && (
              <tr>
                <td colSpan={COLUMNS} className="text-center">
                  <Button type="button" size="small" onClick={older.load}>
                    Load older
                  </Button>
                </td>
              </tr>
            )}
            {older.cut && (
              <tr>
                <td colSpan={COLUMNS} className="text-center text-ink-faint">
                  Holding the most this view keeps. Read older requests in the
                  explorer.
                </td>
              </tr>
            )}
            {!loading && !older.more && !older.cut && !failed && !problem && (
              <tr>
                <td colSpan={COLUMNS} className="text-center text-ink-faint">
                  The oldest stored request: nothing older is kept.
                </td>
              </tr>
            )}
            {problem && (
              <tr>
                <td colSpan={COLUMNS} className="text-bad" role="alert">
                  {problem}
                </td>
              </tr>
            )}
            {(failed || older.state === "failed") && (
              <tr>
                <td colSpan={COLUMNS} className="text-center">
                  <span className="text-bad">
                    Meridian couldn&apos;t read stored requests.
                  </span>{" "}
                  {older.state === "failed" && (
                    <Button type="button" size="small" onClick={older.load}>
                      Try again
                    </Button>
                  )}
                </td>
              </tr>
            )}
          </tbody>
        </Table>
      </div>
    </TableWrap>
  );
};
