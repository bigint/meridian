import type { Metadata } from "next"
import Link from "next/link"
import { AutoRefresh } from "@/components/auto-refresh"
import { Labels, Place } from "@/components/fleet"
import { Badge, PageHeader, TimeAgo } from "@/components/page"
import { pageData } from "@/lib/api/page"
import { api } from "@/lib/api/server"
import { param } from "@/lib/drift"
import { Button } from "@/components/ui/button"
import { Check, Filters } from "@/components/ui/field"

export const metadata: Metadata = { title: "Servers · Meridian" }

export default async function ServersPage({
  searchParams,
}: {
  searchParams: Promise<{ q?: string | string[]; silent?: string | string[] }>
}) {
  const raw = await searchParams
  const q = param(raw.q)
  const silent = Boolean(param(raw.silent))
  const { servers } = pageData(
    await (
      await api()
    ).GET("/api/servers", {
      params: { query: { q, silent: silent || undefined } },
    }),
    "/servers",
  )
  return (
    <>
      <AutoRefresh />
      <PageHeader
        title="Servers"
        meta="Every server named in a Kamal config or reporting through an agent."
      >
        <Filters action="/servers" method="get" className="items-center">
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
          <Check className="items-center">
            <input
              type="checkbox"
              name="silent"
              value="1"
              defaultChecked={silent}
            />{" "}
            <span>Only silent agents</span>
          </Check>
          <Button type="submit">Filter</Button>
        </Filters>
      </PageHeader>

      <div className="table-wrap">
        <table className="table">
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
                    className="mono txt-small"
                  >
                    {server.name}
                  </Link>
                </th>
                <td className="mono txt-small">
                  {server.hostname !== server.name && server.hostname}
                </td>
                <td className="nowrap">
                  <Place server={server} />
                </td>
                <td>
                  <Labels labels={server.labels} />
                </td>
                <td className="mono txt-small">
                  {server.agent_version ?? (
                    <span className="txt-faint">No agent yet</span>
                  )}
                </td>
                <td className="nowrap">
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
              <tr>
                <td colSpan={6} className="table__empty">
                  No servers.
                </td>
              </tr>
            )}
          </tbody>
        </table>
      </div>
    </>
  )
}
