import type { Metadata } from "next"
import { redirect } from "next/navigation"
import { pageData } from "@/lib/api/page"
import { api } from "@/lib/api/server"
import { safeReturnTo } from "@/lib/return-to"
import { SignInForm } from "../../forms"
import { PageTitle } from "@/components/page"

export const metadata: Metadata = { title: "Sign in · Meridian" }

export default async function SignInPage({
  searchParams,
}: {
  searchParams: Promise<{ return_to?: string | string[] }>
}) {
  // A failed call throws: it must not read as "first run is closed".
  const state = pageData(
    await (await api()).GET("/api/first_run"),
    "/session/new",
  )
  if (state.open) redirect("/first_run")

  const { return_to } = await searchParams
  const returnTo = safeReturnTo(
    Array.isArray(return_to) ? return_to[0] : return_to,
  )
  return (
    <>
      <PageTitle>Sign in</PageTitle>
      <SignInForm returnTo={returnTo} />
    </>
  )
}
