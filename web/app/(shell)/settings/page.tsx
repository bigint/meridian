import type { Metadata } from "next"
import { Icon, type IconName } from "@/components/icon"
import { Badge, PageHeader } from "@/components/page"
import { pageData } from "@/lib/api/page"
import { api } from "@/lib/api/server"
import { AccountForm, UserForm } from "./forms"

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
            Signed in as the App from <code>GITHUB_APP_ID</code> and its private
            key.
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
            Set <code>GITHUB_TOKEN</code>, or <code>GITHUB_APP_ID</code> and{" "}
            <code>GITHUB_APP_PRIVATE_KEY</code>.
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
    {
      icon: "kamal",
      name: "Kamal",
      status: settings.connections.kamal.version,
      mono: true,
      detail: "Reads your configs here, and runs your deploys in CI.",
    },
  ]

  return (
    <>
      <PageHeader title="Settings" />
      <div className="grid-2">
        <div className="stack-l">
          <AccountForm account={settings.account} />
          <UserForm user={settings.user} />
        </div>

        <div className="card connections">
          <div className="card__header">Connections</div>
          {connections.map((connection) => (
            <div
              className="row connection"
              data-testid="connection"
              key={connection.name}
            >
              <span className="connection__icon">
                <Icon name={connection.icon} />
              </span>
              <div className="row__body">
                <div className="row__title">{connection.name}</div>
                <div className="row__meta">{connection.detail}</div>
              </div>
              <div className="row__trail">
                <Badge tone={connection.tone} mono={connection.mono}>
                  {connection.status}
                </Badge>
              </div>
            </div>
          ))}
          <div className="card__footer txt-small txt-muted">
            Read from the environment, never stored. See{" "}
            <a className="link" href={`${docsUrl}/reference/environment`}>
              Environment
            </a>
            .
          </div>
        </div>
      </div>
    </>
  )
}
