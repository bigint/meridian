import type { Metadata } from "next"
import Link from "next/link"
import { cache, Fragment } from "react"
import {
  AlertBox,
  EmptyState,
  PageHeader,
  TimeAgo,
  TitledSection,
} from "@/components/page"
import { idParam, pageData } from "@/lib/api/page"
import { api } from "@/lib/api/server"
import { timeAgoInWords } from "@/lib/time"
import { ConfirmButton } from "@/components/confirm-button"
import { proposeWorkflow, syncProject } from "../actions"
import { Button, ButtonLink } from "@/components/ui/button"
import { EmptyRow, Table, TableWrap } from "@/components/ui/table"
import { Facts } from "@/components/ui/facts"
import { Card, CardBody } from "@/components/ui/card"

type Props = { params: Promise<{ id: string }> }

// The project, asked of the API once per request for the title and the page.
const loadProject = cache(async (id: number) => {
  const client = await api()
  const result = await client.GET("/api/projects/{id}", {
    params: { path: { id } },
  })
  return pageData(result, `/projects/${id}`)
})

export async function generateMetadata({ params }: Props): Promise<Metadata> {
  const project = await loadProject(idParam((await params).id))
  return { title: `${project.name} · Meridian` }
}

export default async function ProjectPage({ params }: Props) {
  const id = idParam((await params).id)
  const project = await loadProject(id)

  return (
    <>
      <PageHeader
        title={project.name}
        meta={
          <a
            href={project.repo_url}
            className="font-mono text-xs text-accent hover:underline"
          >
            {project.repo_full_name}
          </a>
        }
      >
        <form action={syncProject.bind(null, id)} className="inline">
          <Button type="submit">Sync now</Button>
        </form>
        <form action={proposeWorkflow.bind(null, id)} className="inline">
          <ConfirmButton
            message={`${project.direct_commits ? "Commit" : "Open a pull request with"} .github/workflows/meridian-deploy.yml?`}
          >
            Add CI workflow
          </ConfirmButton>
        </form>
        <ButtonLink href={`/projects/${id}/edit`} variant="plain">
          Edit
        </ButtonLink>
      </PageHeader>

      {project.sync_error ? (
        <AlertBox
          tone="bad"
          title="Meridian can't read this repository from GitHub"
        >
          <p data-sync-error="">{project.sync_error}</p>
          <p className="text-xs">
            It tries again every 30 seconds. Until it reads the repository, the
            board compares its apps with Git as of{" "}
            <TimeAgo time={project.checked_at} />.
          </p>
        </AlertBox>
      ) : (
        project.unsynced && (
          <AlertBox
            tone="warn"
            title={`Meridian hasn't read this repository from GitHub ${
              project.checked_at
                ? `for ${timeAgoInWords(new Date(project.checked_at), new Date())}`
                : "yet"
            }`}
          >
            <p>Its sync isn&apos;t finishing. Meridian&apos;s log says why.</p>
          </AlertBox>
        )
      )}

      <div className="grid gap-6 lg:grid-cols-2">
        <TitledSection title="Repository">
          <Card>
            <CardBody>
              <Facts>
                <dt>Branch</dt>
                <dd>
                  <code>{project.default_branch}</code>
                </dd>
                <dt>Configs</dt>
                <dd>
                  {project.config_globs.map((glob, i) => (
                    <Fragment key={glob}>
                      {i > 0 && ", "}
                      <code>{glob}</code>
                    </Fragment>
                  ))}
                </dd>
                <dt>Synced</dt>
                <dd>
                  {project.last_synced_sha ? (
                    <a
                      href={project.last_synced_commit_url ?? undefined}
                      className="font-mono"
                    >
                      {project.last_synced_sha.slice(0, 7)}
                    </a>
                  ) : (
                    "never"
                  )}{" "}
                  · <TimeAgo time={project.synced_at} />
                </dd>
                <dt>Checked</dt>
                <dd>
                  <TimeAgo time={project.checked_at} />
                </dd>
                <dt>Changes</dt>
                <dd>
                  {project.direct_commits ? "Direct commits" : "Pull requests"}
                </dd>
              </Facts>
            </CardBody>
          </Card>
        </TitledSection>

        <TitledSection
          title="Parse errors"
          count={project.config_errors.length}
        >
          {project.config_errors.length > 0 ? (
            <ul className="flex flex-col gap-2" data-config-errors="">
              {project.config_errors.map((error, i) => (
                <li key={i}>
                  <AlertBox tone="bad">
                    <div>
                      <code className="font-semibold">
                        {[error.file, error.line]
                          .filter((part) => part !== null)
                          .join(":")}
                      </code>{" "}
                      {error.url && (
                        <a
                          href={error.url}
                          className="text-xs text-accent hover:underline"
                        >
                          view
                        </a>
                      )}
                    </div>
                    <p>{error.message}</p>
                  </AlertBox>
                </li>
              ))}
            </ul>
          ) : (
            <EmptyState title="No parse errors" icon="projects">
              Every config parsed with Kamal {project.kamal_version}.
            </EmptyState>
          )}
        </TitledSection>
      </div>

      <TitledSection title="Configs found" count={project.apps.length}>
        <TableWrap>
          <Table>
            <thead>
              <tr>
                <th scope="col">App</th>
                <th scope="col">Config</th>
                <th scope="col">Destination</th>
                <th scope="col" className="text-end">
                  Servers
                </th>
                <th scope="col">Hostnames</th>
              </tr>
            </thead>
            <tbody>
              {project.apps.map((app) => (
                <tr key={app.id}>
                  <th scope="row">
                    <Link href={`/apps/${app.id}`}>{app.name}</Link>
                  </th>
                  <td className="font-mono text-xs">{app.config_path}</td>
                  <td>{app.destination || "–"}</td>
                  <td className="text-end">{app.servers_count}</td>
                  <td>{app.hostnames.join(", ")}</td>
                </tr>
              ))}
              {project.apps.length === 0 && (
                <EmptyRow columns={5}>No configs matched.</EmptyRow>
              )}
            </tbody>
          </Table>
        </TableWrap>
      </TitledSection>
    </>
  )
}
