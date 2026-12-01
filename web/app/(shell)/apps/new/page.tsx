import type { Metadata } from "next"
import { pageData } from "@/lib/api/page"
import { api } from "@/lib/api/server"
import { param } from "@/lib/drift"
import { NewAppForm } from "./form"

export const metadata: Metadata = { title: "New app · Meridian" }

export default async function NewAppPage({
  searchParams,
}: {
  searchParams: Promise<{ project_id?: string | string[] }>
}) {
  const projectId = Number(param((await searchParams).project_id))
  const form = pageData(await (await api()).GET("/api/apps/new"), "/apps/new")
  return (
    <NewAppForm
      form={form}
      projectId={
        Number.isSafeInteger(projectId) && projectId > 0 ? projectId : undefined
      }
    />
  )
}
