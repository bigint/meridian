import type { Metadata } from "next"
import Link from "next/link"
import { AlertBox, PageHeader } from "@/components/page"
import { idParam, pageData } from "@/lib/api/page"
import { api } from "@/lib/api/server"
import { param } from "@/lib/drift"
import { Card, CardBody } from "@/components/ui/card"
import { Segmented, segmentClass } from "@/components/ui/segmented"
import { ImageForm, RepoForm } from "./service-form"

export const metadata: Metadata = { title: "Add service · Meridian" }

// Add a service to a project: pick GitHub repo or Image, then fill in that
// source's form.
export default async function NewServicePage({
  params,
  searchParams,
}: {
  params: Promise<{ id: string }>
  searchParams: Promise<{ source?: string | string[] }>
}) {
  const id = idParam((await params).id)
  const source = param((await searchParams).source)
  const client = await api()
  const project = pageData(
    await client.GET("/api/projects/{id}", { params: { path: { id } } }),
    `/projects/${id}/new`,
  )
  const github =
    source === "repo"
      ? pageData(await client.GET("/api/github"), `/projects/${id}/new`)
      : null
  // A GITHUB_TOKEN lists repositories without an App, so they are asked
  // for either way.
  const repos =
    source === "repo" ? await client.GET("/api/github/repos") : undefined

  const choices = [
    ["repo", "GitHub repo"],
    ["image", "Image"],
  ] as const

  return (
    <div className="flex max-w-2xl flex-col gap-5">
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
      <Segmented as="nav" aria-label="Source" className="self-start">
        {choices.map(([value, label]) => (
          <Link
            key={value}
            href={`/projects/${project.id}/new?source=${value}`}
            className={segmentClass()}
            aria-current={source === value ? "true" : undefined}
          >
            {label}
          </Link>
        ))}
      </Segmented>

      {source === "repo" && github && !github.connected && !repos?.data && (
        <AlertBox tone="warn" title="Connect GitHub first">
          <p>
            Meridian reads repositories through its GitHub App.{" "}
            <Link href="/settings/github">Set it up in Settings → GitHub</Link>,
            then come back.
          </p>
        </AlertBox>
      )}
      {source === "repo" && github?.connected && !repos?.data && (
        <AlertBox tone="bad" title="GitHub didn't list the repositories">
          <p>
            {(repos?.error as { error?: string } | undefined)?.error ??
              "Try again in a minute."}
          </p>
        </AlertBox>
      )}
      {source === "repo" && repos?.data && (
        <Card>
          <CardBody>
            {repos.data.repos.length === 0 ? (
              <p className="text-ink-muted">
                No repositories yet.{" "}
                <Link href="/settings/github">Install the GitHub App</Link> on
                some, then come back.
              </p>
            ) : (
              <RepoForm projectId={project.id} repos={repos.data.repos} />
            )}
          </CardBody>
        </Card>
      )}
      {source === "image" && (
        <Card>
          <CardBody>
            <ImageForm projectId={project.id} />
          </CardBody>
        </Card>
      )}
      {source !== "repo" && source !== "image" && (
        <p className="text-ink-muted">
          A GitHub repo is built by Meridian on every push to its branch. An
          image is pulled as it is, from a public registry.
        </p>
      )}
    </div>
  )
}
