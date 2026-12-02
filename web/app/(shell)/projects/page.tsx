import type { Metadata } from "next"
import Link from "next/link"
import { Icon } from "@/components/icon"
import { Badge, PageHeader, ShortSha, TimeAgo } from "@/components/page"
import type { components } from "@/lib/api/schema"
import { pageData } from "@/lib/api/page"
import { api } from "@/lib/api/server"
import { pluralize, truncate } from "@/lib/text"
import { timeAgoInWords } from "@/lib/time"
import { ButtonLink } from "@/components/ui/button"

export const metadata: Metadata = { title: "Projects · Meridian" }

type ProjectSummary = components["schemas"]["ProjectSummary"]

// Problems are what stops Meridian reading a project, then what it couldn't
// parse: badges, or "–" when there are none.
function Problems({ project }: { project: ProjectSummary }) {
  const problems: React.ReactNode[] = []
  if (project.sync_error) {
    problems.push(
      <Badge key="sync" tone="bad" tooltip={truncate(project.sync_error, 200)}>
        ✕ Can&apos;t read GitHub
      </Badge>,
    )
  } else if (project.unsynced) {
    problems.push(
      <Badge key="unsynced" tone="warn">
        {project.checked_at
          ? `Not read for ${timeAgoInWords(new Date(project.checked_at), new Date())}`
          : "Not read yet"}
      </Badge>,
    )
  }
  if (project.config_errors_count > 0) {
    problems.push(
      <Badge key="parse" tone="bad">
        ✕ {pluralize(project.config_errors_count, "parse error")}
      </Badge>,
    )
  }
  if (problems.length === 0) return "–"
  return problems.flatMap((badge, i) => (i === 0 ? [badge] : [" ", badge]))
}

export default async function ProjectsPage() {
  const { projects } = pageData(
    await (await api()).GET("/api/projects"),
    "/projects",
  )
  return (
    <>
      <PageHeader
        title="Projects"
        meta="A project is one Git repository that holds Kamal configs."
      >
        <ButtonLink href="/projects/new" variant="primary">
          <Icon name="plus" /> Add project
        </ButtonLink>
      </PageHeader>

      <div className="table-wrap">
        <table className="table">
          <thead>
            <tr>
              <th scope="col">Project</th>
              <th scope="col">Repository</th>
              <th scope="col" className="table__end">
                Apps
              </th>
              <th scope="col">Synced</th>
              <th scope="col">Problems</th>
            </tr>
          </thead>
          <tbody>
            {projects.map((project) => (
              <tr key={project.id}>
                <th scope="row">
                  <Link href={`/projects/${project.id}`}>{project.name}</Link>
                </th>
                <td className="mono txt-small">
                  <a href={project.repo_url}>{project.repo_full_name}</a>
                </td>
                <td className="table__end">{project.apps_count}</td>
                <td className="nowrap">
                  {project.last_synced_sha && (
                    <>
                      <ShortSha sha={project.last_synced_sha} />{" "}
                    </>
                  )}
                  <TimeAgo time={project.synced_at} />
                </td>
                <td>
                  <Problems project={project} />
                </td>
              </tr>
            ))}
            {projects.length === 0 && (
              <tr>
                <td colSpan={5} className="table__empty">
                  No projects yet.
                </td>
              </tr>
            )}
          </tbody>
        </table>
      </div>
    </>
  )
}
