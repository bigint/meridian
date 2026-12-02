import type { Metadata } from "next"
import { cache } from "react"
import { ConfirmButton } from "@/components/confirm-button"
import { PageHeader } from "@/components/page"
import { idParam, pageData } from "@/lib/api/page"
import { api } from "@/lib/api/server"
import { removeProject, updateProject } from "../../actions"
import { ProjectForm } from "../../form"

type Props = { params: Promise<{ id: string }> }

// The project, asked of the API once per request for the title and the page.
const loadProject = cache(async (id: number) => {
  const client = await api()
  const result = await client.GET("/api/projects/{id}", {
    params: { path: { id } },
  })
  return pageData(result, `/projects/${id}/edit`)
})

export async function generateMetadata({ params }: Props): Promise<Metadata> {
  const project = await loadProject(idParam((await params).id))
  return { title: `Edit ${project.name} · Meridian` }
}

export default async function EditProjectPage({ params }: Props) {
  const id = idParam((await params).id)
  const project = await loadProject(id)

  return (
    <>
      <PageHeader title={`Edit ${project.name}`}>
        <form action={removeProject.bind(null, id)} className="inline">
          <ConfirmButton
            variant="danger"
            message="Remove this project from Meridian? Nothing in Git changes."
          >
            Remove project
          </ConfirmButton>
        </form>
      </PageHeader>
      <ProjectForm
        id={id}
        project={{
          name: project.name,
          repo_full_name: project.repo_full_name,
          default_branch: project.default_branch,
          installation_id: project.installation_id,
          config_globs: project.config_globs,
          direct_commits: project.direct_commits,
          deploy_mode: project.deploy_mode,
        }}
        action={updateProject.bind(null, id)}
      />
    </>
  )
}
