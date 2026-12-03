import type { Metadata } from "next"
import Link from "next/link"
import { PageHeader } from "@/components/page"
import { idParam, pageData } from "@/lib/api/page"
import { api } from "@/lib/api/server"
import { param } from "@/lib/drift"
import {
  BackToSources,
  imageChoice,
  repoChoice,
  SourcePicker,
} from "../../source-picker"
import { SourceStep } from "../../source-step"

export const metadata: Metadata = { title: "Add service · Meridian" }

// Add a service to a project, in two steps: where it comes from, then its
// details.
export default async function NewServicePage({
  params,
  searchParams,
}: {
  params: Promise<{ id: string }>
  searchParams: Promise<{ source?: string | string[] }>
}) {
  const id = idParam((await params).id)
  const raw = param((await searchParams).source)
  const source = raw === "repo" || raw === "image" ? raw : undefined
  const base = `/projects/${id}/new`
  const project = pageData(
    await (await api()).GET("/api/projects/{id}", { params: { path: { id } } }),
    base,
  )
  return (
    <div className="mx-auto flex w-full max-w-xl flex-col gap-5 pt-4">
      <PageHeader
        title="Add service"
        meta={
          <>
            to{" "}
            <Link
              href={`/projects/${project.id}`}
              className="text-accent hover:underline"
            >
              {project.name}
            </Link>
          </>
        }
      />
      {source ? (
        <>
          <BackToSources base={base} />
          <SourceStep
            source={source}
            projectId={project.id}
            path={`${base}?source=${source}`}
          />
        </>
      ) : (
        <SourcePicker base={base} choices={[repoChoice, imageChoice]} />
      )}
    </div>
  )
}
