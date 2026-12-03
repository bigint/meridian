import type { Metadata } from "next"
import Link from "next/link"
import { CodeBlock } from "@/components/code-block"
import { Icon } from "@/components/icon"
import { AlertBox, Badge, EmptyState, PageHeader } from "@/components/page"
import { ConnectorState, Phase } from "@/components/tunnels"
import { Propose } from "./connectors/propose"
import { pageData } from "@/lib/api/page"
import { api } from "@/lib/api/server"
import { pluralize } from "@/lib/text"
import { timeAgoInWords } from "@/lib/time"
import { ButtonLink } from "@/components/ui/button"
import { Card, CardHeader, CardBody, CardMeta } from "@/components/ui/card"

export const metadata: Metadata = { title: "Tunnels · Meridian" }

export default async function TunnelsPage() {
  const { tunnels } = pageData(
    await (await api()).GET("/api/tunnels"),
    "/tunnels",
  )
  const problems = tunnels.filter((t) => t.problems).length
  const total = pluralize(tunnels.length, "Cloudflare Tunnel")
  const summary =
    tunnels.length === 0
      ? "No Cloudflare Tunnel yet."
      : problems === 0
        ? `${total}. Every connector is running.`
        : `${total}. ${problems} ${problems === 1 ? "needs" : "need"} attention.`
  const now = new Date()
  return (
    <>
      <PageHeader title="Tunnels" meta={summary}>
        <ButtonLink href="/tunnels/setup" variant="primary">
          <Icon name="plus" /> Set up a tunnel
        </ButtonLink>
      </PageHeader>

      {tunnels.length === 0 && (
        <EmptyState title="No tunnels yet" icon="tunnels">
          <p>
            One Cloudflare Tunnel can serve every app, with a connector on each
            server and no open ports. Meridian reads it from Git and the agents
            and never calls Cloudflare.
          </p>
        </EmptyState>
      )}

      {tunnels.map((tunnel) => {
        const served = tunnel.coverage.filter((c) => c.full)
        const gaps = tunnel.coverage.filter((c) => c.partial)
        const elsewhere = tunnel.coverage.filter((c) => c.none)
        const missing = tunnel.connectors.filter(
          (c) => c.state === "missing" && c.boot_command,
        )
        // A nodes project's nodes start their own connectors.
        const nodes = tunnel.project.deploy_mode === "nodes"
        return (
          <Card
            as="section"
            key={tunnel.anchor}
            aria-labelledby={tunnel.anchor}
          >
            <CardHeader>
              <h2 id={tunnel.anchor} className="flex items-center gap-2">
                <Icon name="tunnels" />
                <span className="font-mono">{tunnel.name}</span>
                <span className="text-xs text-ink-muted">
                  {tunnel.project.repo_full_name} ·{" "}
                  {tunnel.config_paths.map((p, i) => (
                    <span key={p}>
                      {i > 0 && ", "}
                      <code>{p}</code>
                    </span>
                  ))}
                </span>
              </h2>
              <div className="flex items-center gap-2">
                <ButtonLink
                  href={`/tunnels/setup?project=${tunnel.project.id}`}
                  variant="plain"
                >
                  Steps
                </ButtonLink>
                {!nodes && tunnel.config_paths.length === 1 && (
                  <ButtonLink
                    href={`/tunnels/connectors?project=${tunnel.project.id}&secret=${encodeURIComponent(tunnel.secret_name)}`}
                  >
                    Edit connectors
                  </ButtonLink>
                )}
              </div>
            </CardHeader>
            <CardMeta>
              <span>
                Token <code>{tunnel.secret_name}</code>{" "}
                {tunnel.token_set_at ? (
                  <Badge
                    tone="ok"
                    tooltip={`Set from Meridian ${timeAgoInWords(new Date(tunnel.token_set_at), now)} ago`}
                  >
                    set
                  </Badge>
                ) : (
                  <Badge tooltip="Meridian hasn't set this secret. It may be set on GitHub directly.">
                    not set here
                  </Badge>
                )}
              </span>
              <span>
                {tunnel.running_count} of {tunnel.connectors.length} connectors
                running
              </span>
              <span>Serves {pluralize(served.length, "app")}</span>
            </CardMeta>
            <CardBody>
              {tunnel.new_config && (
                <div className="mb-6 flex flex-col gap-3">
                  <AlertBox tone="warn" title="Commit the new connector config">
                    <p>
                      Every node runs each app whose roles list{" "}
                      <code>{'"*"'}</code>, so one connector on every node
                      replaces the connectors on named servers in{" "}
                      <code>{tunnel.new_config.path}</code>. Each node starts
                      its connector once its apps are running.
                    </p>
                    {tunnel.new_config.problems.length > 0 && (
                      <ul>
                        {tunnel.new_config.problems.map((p) => (
                          <li key={p}>{p}</li>
                        ))}
                      </ul>
                    )}
                  </AlertBox>
                  {tunnel.new_config.content && (
                    <Propose
                      project={tunnel.project.id}
                      secret={tunnel.secret_name}
                      hosts={["*"]}
                      direct={tunnel.project.direct_commits}
                    >
                      <CodeBlock
                        code={tunnel.new_config.content}
                        label={tunnel.new_config.path}
                      />
                    </Propose>
                  )}
                </div>
              )}
              <div className="grid gap-6 lg:grid-cols-2">
                <div className="flex flex-col gap-3">
                  <Phase as="h3">Connectors</Phase>
                  {nodes && tunnel.connectors.length === 0 && (
                    <p className="text-ink-muted">
                      No nodes yet. Each server given the node role starts a
                      connector once its apps are running.
                    </p>
                  )}
                  <ul className="flex flex-col gap-2">
                    {tunnel.connectors.map((c) => (
                      <li
                        key={`${c.name}-${c.host}`}
                        className="flex items-center gap-2"
                      >
                        <ConnectorState state={c.state} />
                        <span className="font-mono text-xs whitespace-nowrap">
                          {c.server_id ? (
                            <Link href={`/servers/${c.server_id}`}>
                              {c.host}
                            </Link>
                          ) : (
                            c.host
                          )}
                        </span>
                      </li>
                    ))}
                  </ul>
                  {missing.map((c) => (
                    <div key={c.host} className="flex flex-col gap-3">
                      <p className="text-xs text-ink-muted">
                        Start <span className="font-mono">{c.host}</span>&apos;s
                        with
                      </p>
                      <CodeBlock code={c.boot_command} label="Terminal" />
                    </div>
                  ))}
                </div>
                <div className="flex flex-col gap-3">
                  <Phase as="h3">Apps it can serve</Phase>
                  {nodes && (
                    <p className="text-ink-muted">
                      Every node runs each app whose roles list{" "}
                      <code>&quot;*&quot;</code>, and a connector.
                    </p>
                  )}
                  {served.length > 0 ? (
                    <ul className="flex flex-col gap-2">
                      {served.map((c) => (
                        <li
                          key={c.app.id}
                          className="flex flex-wrap items-center gap-2"
                        >
                          <Badge tone="ok">✓ every connector</Badge>
                          <Link href={`/apps/${c.app.id}`}>{c.app.name}</Link>
                          <span className="font-mono text-xs text-ink-muted">
                            {c.hostnames.join(", ")}
                          </span>
                        </li>
                      ))}
                    </ul>
                  ) : (
                    <p className="text-ink-muted">
                      No app runs on every connector&apos;s server yet.
                    </p>
                  )}
                  {gaps.map((c) => (
                    <AlertBox
                      key={c.app.id}
                      tone="warn"
                      title={`Don't route ${c.app.name} through this tunnel yet`}
                    >
                      <p>
                        It isn&apos;t on{" "}
                        {c.missing.map((h, i) => (
                          <span key={h}>
                            {i > 0 && ", "}
                            <code>{h}</code>
                          </span>
                        ))}
                        , so Cloudflare could send its requests there, where
                        Torii answers 404. Add those servers to{" "}
                        <code>{c.config_path}</code> first.
                      </p>
                    </AlertBox>
                  ))}
                  {elsewhere.length > 0 && (
                    <p className="text-xs text-ink-muted">
                      On no connector&apos;s server, so not for this tunnel:{" "}
                      {elsewhere.map((c, i) => (
                        <span key={c.app.id}>
                          {i > 0 && ", "}
                          <Link href={`/apps/${c.app.id}`}>{c.app.name}</Link>
                        </span>
                      ))}
                      .
                    </p>
                  )}
                </div>
              </div>
            </CardBody>
          </Card>
        )
      })}
    </>
  )
}
