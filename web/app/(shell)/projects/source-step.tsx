import Link from "next/link"
import { AlertBox } from "@/components/page"
import { pageData } from "@/lib/api/page"
import { api } from "@/lib/api/server"
import { Card, CardBody } from "@/components/ui/card"
import { ImageForm, RepoForm } from "./[id]/new/service-form"

// SourceStep is the second step of making a service: the form for the
// source picked, for project projectId or, with none, for a new project.
export async function SourceStep({
  source,
  projectId,
  path,
}: {
  source: "repo" | "image"
  projectId?: number
  path: string
}) {
  if (source === "image") {
    return (
      <Card>
        <CardBody>
          <ImageForm projectId={projectId} />
        </CardBody>
      </Card>
    )
  }
  const client = await api()
  const github = pageData(await client.GET("/api/github"), path)
  // A GITHUB_TOKEN lists repositories without an App, so they are asked
  // for either way.
  const repos = await client.GET("/api/github/repos")
  if (!repos.data) {
    return github.connected ? (
      <AlertBox tone="bad" title="GitHub didn't list the repositories">
        <p>
          {(repos.error as { error?: string } | undefined)?.error ??
            "Try again in a minute."}
        </p>
      </AlertBox>
    ) : (
      <AlertBox tone="warn" title="Connect GitHub first">
        <p>
          Meridian reads repositories through its GitHub App.{" "}
          <Link href="/settings/github">Set it up in Settings → GitHub</Link>,
          then come back.
        </p>
      </AlertBox>
    )
  }
  return (
    <Card>
      <CardBody>
        {repos.data.repos.length === 0 ? (
          <p className="text-ink-muted">
            No repositories yet.{" "}
            <Link href="/settings/github">Install the GitHub App</Link> on some,
            then come back.
          </p>
        ) : (
          <RepoForm projectId={projectId} repos={repos.data.repos} />
        )}
      </CardBody>
    </Card>
  )
}
