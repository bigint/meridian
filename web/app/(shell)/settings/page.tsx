import Link from "next/link"
import type { Metadata } from "next"
import { Icon, type IconName } from "@/components/icon"
import { Badge, PageHeader } from "@/components/page"
import { pageData } from "@/lib/api/page"
import { api } from "@/lib/api/server"
import { AccountForm, UserForm } from "./forms"
import { ButtonLink } from "@/components/ui/button"
import { Card, CardBody, CardHeader, CardFooter } from "@/components/ui/card"
import { Row, RowBody, RowMeta, RowTitle, RowTrail } from "@/components/ui/row"

export const metadata: Metadata = { title: "Settings · Meridian" }

const docsUrl = "https://meridian.yoginth.com"

type Connection = {
  icon: IconName
  name: string
  status: string
  tone?: "ok" | "bad"
  mono?: boolean
  detail: React.ReactNode
}

function githubConnection(github: {
  mode: "app" | "token" | "none"
  app_id: string | null
}): Connection {
  switch (github.mode) {
    case "token":
      return {
        icon: "git_host",
        name: "GitHub",
        status: "Token",
        detail: (
          <>
            A personal access token from <code>GITHUB_TOKEN</code>. A GitHub App
            limits access to the repositories you pick.
          </>
        ),
      }
    case "app":
      return {
        icon: "git_host",
        name: "GitHub",
        status: `App ${github.app_id ?? ""}`,
        tone: "ok",
        detail: (
          <>
            Signed in as Meridian&apos;s GitHub App.{" "}
            <Link
              className="text-accent hover:underline"
              href="/settings/github"
            >
              Repositories
            </Link>
          </>
        ),
      }
    case "none":
      return {
        icon: "git_host",
        name: "GitHub",
        status: "Not connected",
        tone: "bad",
        detail: (
          <>
            <Link
              className="text-accent hover:underline"
              href="/settings/github"
            >
              Create a GitHub App
            </Link>{" "}
            in one click.
          </>
        ),
      }
  }
}

export default async function SettingsPage() {
  const settings = pageData(
    await (await api()).GET("/api/settings"),
    "/settings",
  )
  const connections: Connection[] = [
    githubConnection(settings.connections.github),
  ]

  return (
    <>
      <PageHeader title="Settings" />
      <div className="grid gap-6 lg:grid-cols-2">
        <div className="flex flex-col gap-5">
          <AccountForm account={settings.account} />
          <UserForm user={settings.user} />
          <Card>
            <CardHeader>People</CardHeader>
            <CardBody>
              <div className="flex flex-col items-start gap-3">
                <p className="text-ink-muted">
                  Invite your team. Everyone signs in as themselves.
                </p>
                <ButtonLink href="/settings/people" size="small">
                  Manage people
                </ButtonLink>
              </div>
            </CardBody>
          </Card>
        </div>

        <Card className="self-start">
          <CardHeader>Connections</CardHeader>
          <div>
            {connections.map((connection) => (
              <Row
                as="div"
                align="start"
                data-testid="connection"
                key={connection.name}
              >
                <span className="grid size-8 shrink-0 place-items-center rounded-md border border-line bg-surface text-ink-muted">
                  <Icon name={connection.icon} />
                </span>
                <RowBody>
                  <RowTitle>{connection.name}</RowTitle>
                  <RowMeta>{connection.detail}</RowMeta>
                </RowBody>
                <RowTrail className="mt-0.5">
                  <Badge tone={connection.tone} mono={connection.mono}>
                    {connection.status}
                  </Badge>
                </RowTrail>
              </Row>
            ))}
          </div>
          <CardFooter>
            Secrets are sealed with <code>MERIDIAN_SECRETS_KEY</code> and never
            shown. See{" "}
            <a
              className="text-accent hover:underline"
              href={`${docsUrl}/reference/environment`}
            >
              Environment
            </a>
            .
          </CardFooter>
        </Card>
      </div>
    </>
  )
}
