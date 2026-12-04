"use client";

import Link from "next/link";
import { memo } from "react";
import { formatValue, type Range } from "@/components/charts/format";
import { Icon } from "@/components/icon";
import { Badge } from "@/components/page";
import { Button } from "@/components/ui/button";
import { EmptyRow, Table, TableWrap } from "@/components/ui/table";
import { Truncate } from "@/components/ui/text";
import { clockSeconds } from "@/lib/time";
import { type Request, statusTone } from "./requests";
import type { Stored } from "./use-requests";

const COLUMNS = 8;

// One request. Memoised: a row is the same object until its request
// changes, so a new batch draws only the rows it brought.
const RequestRow = memo(({ r, name }: { r: Request; name: string }) => {
  return (
    <tr>
      <td className="whitespace-nowrap">{clockSeconds(r.at)}</td>
      <td className="text-end">
        <Badge tone={statusTone(r.status)} mono>
          {r.status}
        </Badge>
      </td>
      <td>{r.method}</td>
      <td className="w-full max-w-0">
        <Truncate text={`${r.host}${r.path}`} />
      </td>
      <td className="text-end whitespace-nowrap">
        {formatValue(r.took, "ms")}
      </td>
      <td className="whitespace-nowrap">
        {r.forwarded ? (
          <span className="text-ink-faint">forwarded</span>
        ) : r.serviceId != null ? (
          <Link href={`/services/${r.serviceId}`}>{name}</Link>
        ) : (
          name
        )}
      </td>
      <td className="whitespace-nowrap">
        {r.server}
        {r.via && <span className="text-ink-faint"> via {r.via}</span>}
      </td>
      <td>{r.country}</td>
    </tr>
  );
});
RequestRow.displayName = "RequestRow";

// The requests, newest first, and below them where the stored pages stand:
// loading, Load older, the range's start, or what went wrong.
export const RequestsTable = ({
  shown,
  any,
  nameOf,
  stored,
  full,
  unavailable,
  problem,
  range,
  onLoadOlder
}: {
  shown: readonly Request[];
  // There are rows, before the filters.
  any: boolean;
  nameOf: (r: Request) => string;
  stored: Stored;
  // The list holds the most it keeps.
  full: boolean;
  // ClickHouse isn't answering (said above the table).
  unavailable: boolean;
  // A 422's own sentence.
  problem: string | null;
  range: Range;
  onLoadOlder: () => void;
}) => {
  return (
    <TableWrap>
      <div className="max-h-160 overflow-y-auto">
        <Table className="w-full" aria-label="Requests, newest first">
          <thead className="sticky top-0 z-10">
            <tr>
              <th scope="col">Time (UTC)</th>
              <th scope="col" className="text-end">
                Code
              </th>
              <th scope="col">Method</th>
              <th scope="col">Host and path</th>
              <th scope="col" className="text-end">
                Took
              </th>
              <th scope="col">Service</th>
              <th scope="col">Served by</th>
              <th scope="col">Country</th>
            </tr>
          </thead>
          <tbody className="font-mono text-xs">
            {shown.length === 0 && !stored.loading && (
              <EmptyRow columns={COLUMNS}>
                {any
                  ? "No requests match."
                  : "No requests yet. Each one any service serves shows up here, with the server that answered."}
              </EmptyRow>
            )}
            {shown.map((r) => (
              <RequestRow key={r.id} r={r} name={nameOf(r)} />
            ))}
            {(stored.loading || (stored.next && stored.error == null)) && (
              <tr>
                <td colSpan={COLUMNS} className="text-center">
                  {stored.loading ? (
                    <span
                      className="inline-flex items-center gap-2 py-1 text-ink-faint"
                      role="status"
                    >
                      <Icon
                        name="spinner"
                        className="motion-safe:animate-spin"
                      />
                      Loading older requests
                    </span>
                  ) : full ? (
                    <span className="text-ink-faint">
                      Holding the most this view keeps. Narrow it by service, or
                      read older requests in the explorer.
                    </span>
                  ) : (
                    <Button type="button" size="small" onClick={onLoadOlder}>
                      Load older
                    </Button>
                  )}
                </td>
              </tr>
            )}
            {stored.started &&
              !stored.loading &&
              !stored.next &&
              !stored.error && (
                <tr>
                  <td colSpan={COLUMNS} className="text-center text-ink-faint">
                    Start of the {range}: nothing older is kept in it.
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
            {stored.error != null && !unavailable && !problem && (
              <tr>
                <td colSpan={COLUMNS} className="text-center">
                  <span className="text-bad">
                    Meridian couldn&apos;t read stored requests.
                  </span>{" "}
                  <Button type="button" size="small" onClick={onLoadOlder}>
                    Try again
                  </Button>
                </td>
              </tr>
            )}
          </tbody>
        </Table>
      </div>
    </TableWrap>
  );
};
