import type { Metadata } from "next"
import Link from "next/link"
import { AutoRefresh } from "@/components/auto-refresh"
import { ConfirmButton } from "@/components/confirm-button"
import { DeploymentStatus } from "@/components/deployment-status"
import { Icon } from "@/components/icon"
import { EmptyState, PageHeader, TitledSection } from "@/components/page"
import { idParam, pageData } from "@/lib/api/page"
import { api } from "@/lib/api/server"
import { pluralize } from "@/lib/text"
import { ButtonLink } from "@/components/ui/button"
import { Card, CardBody, CardHeader } from "@/components/ui/card"
import { Facts } from "@/components/ui/facts"
import { deleteProject } from "../actions"

export const metadata: Metadata = { title: "Project · Meridian" }

export default async function ProjectPage({
  params,
}: {
  params: Promise<{ id: string }>
}) {
  const id = idParam((await params).id)
  const project = pageData(
    await (await api()).GET("/api/projects/{id}", { params: { path: { id } } }),
    `/projects/${id}`,
  )
  return (
    <div className="flex flex-col gap-5">
      <AutoRefresh />
      <PageHeader
        title={project.name}
        meta={pluralize(project.services.length, "service")}
      >
        <ButtonLink href={`/projects/${project.id}/new`} variant="primary">
          <Icon name="plus" /> Add service
        </ButtonLink>
      </PageHeader>

      {project.services.length === 0 ? (
        <EmptyState title="No services yet" icon="apps">
          Add one from a GitHub repo, which Meridian builds, or from an image.
        </EmptyState>
      ) : (
        <ul className="grid grid-cols-1 gap-4 md:grid-cols-2 xl:grid-cols-3">
          {project.services.map((service) => (
            <li key={service.id}>
              <Card>
                <CardHeader>
                  <Link href={`/services/${service.id}`}>{service.name}</Link>
                  <DeploymentStatus status={service.status} />
                </CardHeader>
                <CardBody>
                  <Facts>
                    <dt>Source</dt>
                    <dd className="font-mono text-xs">
                      {service.source.kind === "image"
                        ? service.source.image
                        : `${service.source.repo} · ${service.source.branch}`}
                    </dd>
                    <dt>Domain</dt>
                    <dd>
                      {service.domain ? (
                        <a
                          href={`https://${service.domain}`}
                          className="font-mono text-xs"
                        >
                          {service.domain}
                        </a>
                      ) : (
                        <span className="text-ink-faint">None yet</span>
                      )}
                    </dd>
                  </Facts>
                </CardBody>
              </Card>
            </li>
          ))}
        </ul>
      )}

      <TitledSection title="Danger">
        <form action={deleteProject.bind(null, project.id)}>
          <ConfirmButton
            message={`Delete ${project.name} and its ${pluralize(project.services.length, "service")}? Meridian removes them from their nodes.`}
            variant="danger"
          >
            Delete project
          </ConfirmButton>
        </form>
      </TitledSection>
    </div>
  )
}
