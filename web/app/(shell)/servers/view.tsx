"use client";

import { useQuery } from "@tanstack/react-query";
import Link from "next/link";
import { useSearchParams } from "next/navigation";
import { AutoRefresh } from "@/components/auto-refresh";
import { Labels, Place } from "@/components/fleet";
import { Badge, PageHeader, TimeAgo } from "@/components/page";
import { Pending } from "@/components/pending";
import { Button, ButtonLink } from "@/components/ui/button";
import { Check, Filters } from "@/components/ui/field";
import { EmptyRow, Table, TableWrap } from "@/components/ui/table";
import { queries } from "@/lib/api/queries";

// Servers: every one that joined or reports, searchable.
export function ServersView() {
  const search = useSearchParams();
  const q = search.get("q") ?? undefined;
  const silent = Boolean(search.get("silent"));
  const read = useQuery(queries.servers({ q, silent: silent || undefined }));
  if (!read.data) return <Pending queries={[read]} />;
  const { servers } = read.data;
  return (
    <>
      <AutoRefresh />
      <PageHeader
        title="Servers"
        meta="Every server that joined Meridian or reports through an agent."
      >
        <ButtonLink href="/servers/add" variant="primary">
          Add server
        </ButtonLink>
        <Filters key={search.toString()} action="/servers" align="center">
          <label htmlFor="q" className="sr-only">
            Search servers
          </label>
          <input
            type="search"
            id="q"
            name="q"
            defaultValue={q}
            placeholder="Search servers"
          />
          <Check align="center">
            <input
              type="checkbox"
              name="silent"
              value="1"
              defaultChecked={silent}
            />{" "}
            <span>Only servers not reporting</span>
          </Check>
          <Button type="submit">Filter</Button>
        </Filters>
      </PageHeader>

      <TableWrap>
        <Table>
          <thead>
            <tr>
              <th scope="col">Server</th>
              <th scope="col">Hostname</th>
              <th scope="col">Place</th>
              <th scope="col">Labels</th>
              <th scope="col">Agent</th>
              <th scope="col">Last seen</th>
            </tr>
          </thead>
          <tbody>
            {servers.map((server) => (
              <tr key={server.id}>
                <th scope="row">
                  <Link
                    href={`/servers/${server.id}`}
                    className="font-mono text-xs"
                  >
                    {server.name}
                  </Link>
                </th>
                <td className="font-mono text-xs">
                  {server.hostname !== server.name && server.hostname}
                </td>
                <td className="whitespace-nowrap">
                  <Place server={server} />
                </td>
                <td>
                  <Labels labels={server.labels} />
                </td>
                <td className="font-mono text-xs">
                  {server.agent_version ?? (
                    <span className="text-ink-faint">No agent yet</span>
                  )}
                </td>
                <td className="whitespace-nowrap">
                  <TimeAgo time={server.last_seen_at} />
                  {server.stale && (
                    <>
                      {" "}
                      <Badge>Silent</Badge>
                    </>
                  )}
                </td>
              </tr>
            ))}
            {servers.length === 0 && (
              <EmptyRow columns={6}>No servers.</EmptyRow>
            )}
          </tbody>
        </Table>
      </TableWrap>
    </>
  );
}
