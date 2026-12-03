import type { Metadata } from "next"
import { PageHeader } from "@/components/page"
import { param } from "@/lib/drift"
import { Card, CardBody } from "@/components/ui/card"
import { ProjectForm } from "../project-form"
import {
  BackToSources,
  emptyChoice,
  imageChoice,
  repoChoice,
  SourcePicker,
} from "../source-picker"
import { SourceStep } from "../source-step"

export const metadata: Metadata = { title: "New project · Meridian" }

const steps = {
  repo: "Pick a repository and the branch to deploy.",
  image: "Name the image to run.",
  empty: "Name the project.",
} as const

// New project, in two steps: what to deploy, then its details.
export default async function NewProjectPage({
  searchParams,
}: {
  searchParams: Promise<{ source?: string | string[] }>
}) {
  const raw = param((await searchParams).source)
  const source =
    raw === "repo" || raw === "image" || raw === "empty" ? raw : undefined
  const base = "/projects/new"
  return (
    <div className="mx-auto flex w-full max-w-xl flex-col gap-5 pt-4">
      <PageHeader
        title="New project"
        meta={source ? steps[source] : "What would you like to deploy?"}
      />
      {!source && (
        <SourcePicker
          base={base}
          choices={[repoChoice, imageChoice, emptyChoice]}
        />
      )}
      {source && <BackToSources base={base} />}
      {(source === "repo" || source === "image") && (
        <SourceStep source={source} path={`${base}?source=${source}`} />
      )}
      {source === "empty" && (
        <Card>
          <CardBody>
            <ProjectForm />
          </CardBody>
        </Card>
      )}
    </div>
  )
}
