import type { Metadata } from "next"
import { PageTitle } from "@/components/page"
import { InviteForm } from "../../forms"

export const metadata: Metadata = { title: "Join · Meridian" }

export default async function InvitePage({
  params,
}: {
  params: Promise<{ token: string }>
}) {
  const { token } = await params
  return (
    <>
      <div className="flex flex-col gap-1">
        <PageTitle>Join Meridian</PageTitle>
        <p className="text-ink-muted">
          You were invited. Pick your name and a password; you sign in with the
          email address the invite was sent to.
        </p>
      </div>
      <InviteForm token={token} />
    </>
  )
}
