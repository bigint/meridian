import type { Metadata } from "next"
import { redirect } from "next/navigation"
import { api } from "@/lib/api/server"
import { FirstRunForm } from "../forms"

export const metadata: Metadata = { title: "Welcome · Meridian" }

export default async function FirstRunPage() {
  const { data } = await (await api()).GET("/api/first_run")
  if (!data?.open) redirect("/")

  return (
    <>
      <div className="flex-col gap-xs">
        <h1 className="page-header__title">Welcome to Meridian</h1>
        <p className="txt-muted">
          Create your account. Meridian has one user: you.
        </p>
      </div>
      <FirstRunForm />
    </>
  )
}
