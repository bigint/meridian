import type { Metadata } from "next"
import { redirect } from "next/navigation"
import { api } from "@/lib/api/server"
import { safeReturnTo } from "@/lib/return-to"
import { SignInForm } from "../../forms"

export const metadata: Metadata = { title: "Sign in · Meridian" }

export default async function SignInPage({
  searchParams,
}: {
  searchParams: Promise<{ return_to?: string | string[] }>
}) {
  const { data } = await (await api()).GET("/api/first_run")
  if (data?.open) redirect("/first_run")

  const { return_to } = await searchParams
  const returnTo = safeReturnTo(
    Array.isArray(return_to) ? return_to[0] : return_to,
  )
  return (
    <>
      <h1 className="page-header__title">Sign in</h1>
      <SignInForm returnTo={returnTo} />
    </>
  )
}
