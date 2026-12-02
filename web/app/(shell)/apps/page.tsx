import type { Metadata } from "next"
import Link from "next/link"
import { shortVersion } from "@/components/fleet"
import { Icon } from "@/components/icon"
import { Badge, PageHeader, TimeAgo } from "@/components/page"
import { pageData } from "@/lib/api/page"
import { api } from "@/lib/api/server"
import { param } from "@/lib/drift"
import { ButtonLink } from "@/components/ui/button"
import { Filters } from "@/components/ui/field"
import { EmptyRow, Table, TableWrap } from "@/components/ui/table"

export const metadata: Metadata = { title: "Apps · Meridian" }

export default async function AppsPage({
  searchParams,
}: {
  searchParams: Promise<{ q?: string | string[] }>
}) {
  const q = param((await searchParams).q)
  const { apps } = pageData(
    await (await api()).GET("/api/apps", { params: { query: { q } } }),
    "/apps",
  )
  return (
    <>
      <PageHeader
        title="Apps"
        meta="Every Kamal config in your infra repositories, one row per destination."
      >
        <Filters action="/apps" method="get">
          <label htmlFor="q" className="sr-only">
            Search apps
          </label>
          <input
            type="search"
            id="q"
            name="q"
            defaultValue={q}
            placeholder="Search apps"
          />
        </Filters>
        <ButtonLink href="/apps/new" variant="primary">
          <Icon name="plus" /> New app
        </ButtonLink>
      </PageHeader>

      <TableWrap>
        <Table>
          <thead>
            <tr>
              <th scope="col">App</th>
              <th scope="col">Project</th>
              <th scope="col">Kind</th>
              <th scope="col">Hostnames</th>
              <th scope="col">Config</th>
              <th scope="col">Latest release</th>
            </tr>
          </thead>
          <tbody>
            {apps.map((app) => (
              <tr key={app.id}>
                <th scope="row">
                  <Link href={`/apps/${app.id}`}>{app.name}</Link>
                </th>
                <td>
                  <Link href={`/projects/${app.project.id}`}>
                    {app.project.name}
                  </Link>
                </td>
                <td>
                  <Badge>{app.kind}</Badge>
                </td>
                <td>{app.hostnames.join(", ")}</td>
                <td className="font-mono text-xs">
                  {app.config_path}
                  {app.destination && ` -d ${app.destination}`}
                </td>
                <td className="whitespace-nowrap">
                  {app.release && (
                    <>
                      <code className="text-ink">
                        {shortVersion(app.release.version)}
                      </code>{" "}
                      <span className="text-xs">
                        <TimeAgo time={app.release.committed_at} />
                      </span>
                    </>
                  )}
                </td>
              </tr>
            ))}
            {apps.length === 0 && (
              <EmptyRow columns={6}>
                {q
                  ? "No apps match."
                  : "No apps yet. They appear when a project syncs."}
              </EmptyRow>
            )}
          </tbody>
        </Table>
      </TableWrap>
    </>
  )
}
