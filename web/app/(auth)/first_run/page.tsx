import type { Metadata } from "next"
import { redirect } from "next/navigation"
import { pageData } from "@/lib/api/page"
import { api } from "@/lib/api/server"
import { FirstRunForm } from "../forms"
import { PageTitle } from "@/components/page"

export const metadata: Metadata = { title: "Welcome · Meridian" }

export default async function FirstRunPage() {
  // A failed call throws: it must not read as "first run is closed".
  const state = pageData(
    await (await api()).GET("/api/first_run"),
    "/first_run",
  )
  if (!state.open) redirect("/")

  return (
    <>
      <div className="flex flex-col gap-1">
        <PageTitle>Welcome to Meridian</PageTitle>
        <p className="text-ink-muted">
          Create your account. You can invite your team once you&apos;re in.
        </p>
      </div>
      <FirstRunForm />
    </>
  )
}
