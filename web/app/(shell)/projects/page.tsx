import type { Metadata } from "next"
import Link from "next/link"
import { PageHeader, TimeAgo } from "@/components/page"
import { pageData } from "@/lib/api/page"
import { api } from "@/lib/api/server"
import { Card, CardBody, CardHeader } from "@/components/ui/card"
import { Split, SplitAside, SplitMain } from "@/components/ui/split"
import { EmptyRow, Table, TableWrap } from "@/components/ui/table"
import { ProjectForm } from "./project-form"

export const metadata: Metadata = { title: "Projects · Meridian" }

export default async function ProjectsPage() {
  const { projects } = pageData(
    await (await api()).GET("/api/projects"),
    "/projects",
  )
  return (
    <>
      <PageHeader
        title="Projects"
        meta="A project groups the services that make up one thing you run."
      />
      <Split>
        <SplitMain>
          <TableWrap>
            <Table>
              <thead>
                <tr>
                  <th scope="col">Project</th>
                  <th scope="col" className="text-end">
                    Services
                  </th>
                  <th scope="col">Made</th>
                </tr>
              </thead>
              <tbody>
                {projects.map((project) => (
                  <tr key={project.id}>
                    <th scope="row">
                      <Link href={`/projects/${project.id}`}>
                        {project.name}
                      </Link>
                    </th>
                    <td className="text-end">{project.services_count}</td>
                    <td className="whitespace-nowrap">
                      <TimeAgo time={project.created_at} />
                    </td>
                  </tr>
                ))}
                {projects.length === 0 && (
                  <EmptyRow columns={3}>
                    No projects yet. Make one to add services to it.
                  </EmptyRow>
                )}
              </tbody>
            </Table>
          </TableWrap>
        </SplitMain>
        <SplitAside as="div">
          <Card>
            <CardHeader>Make a project</CardHeader>
            <CardBody>
              <ProjectForm />
            </CardBody>
          </Card>
        </SplitAside>
      </Split>
    </>
  )
}
