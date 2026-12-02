import type { Metadata } from "next"
import { PageHeader } from "@/components/page"
import { createProject } from "../actions"
import { ProjectForm } from "../form"

export const metadata: Metadata = { title: "Add project · Meridian" }

export default function NewProjectPage() {
  return (
    <>
      <PageHeader
        title="Add project"
        meta="Point Meridian at a repository of Kaji configs."
      />
      <ProjectForm action={createProject} />
    </>
  )
}
