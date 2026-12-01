import type { Metadata } from "next"
import Link from "next/link"
import { Fragment } from "react"
import { CodeBlock } from "@/components/code-block"
import { AlertBox, Badge, EmptyState, PageHeader } from "@/components/page"
import { Step } from "@/components/tunnels"
import { pageData } from "@/lib/api/page"
import { api } from "@/lib/api/server"
import { pluralize } from "@/lib/text"

export const metadata: Metadata = { title: "Set up a tunnel · Meridian" }

function list(value: string | string[] | undefined): string[] {
  return (Array.isArray(value) ? value : value ? [value] : []).filter(Boolean)
}

export default async function TunnelSetupPage({
  searchParams,
}: {
  searchParams: Promise<{
    project?: string | string[]
    hosts?: string | string[]
    "hosts[]"?: string | string[]
  }>
}) {
  const raw = await searchParams
  const project = Number(list(raw.project)[0])
  const hosts = [...list(raw.hosts), ...list(raw["hosts[]"])]
  const setup = pageData(
    await (
      await api()
    ).GET("/api/tunnels/setup", {
      params: {
        query: {
          project:
            Number.isSafeInteger(project) && project > 0 ? project : undefined,
          hosts: hosts.length ? hosts : undefined,
        },
      },
    }),
    "/tunnels/setup",
  )
  const served = setup.coverage.filter((c) => c.full)
  const gaps = setup.coverage.filter((c) => c.partial)
  return (
    <>
      <PageHeader
        title="Set up a tunnel"
        meta="One Cloudflare Tunnel for every app: a connector on each server, no open ports, and HTTPS from Cloudflare."
      >
        <Link href="/tunnels" className="btn">
          All tunnels
        </Link>
      </PageHeader>

      {!setup.project ? (
        <EmptyState title="No projects yet" icon="projects">
          <p>
            Add a project first. A tunnel serves apps Meridian already knows
            from Git.
          </p>
        </EmptyState>
      ) : (
        <div className="split">
          <div className="split__main">
            <section aria-labelledby="phase-cloudflare">
              <h2 id="phase-cloudflare" className="walk__phase">
                In Cloudflare
              </h2>
              <ol className="walk">
                <Step number={1} title="Create the tunnel" done={false}>
                  <p className="walk__text">
                    Open <strong>Networking → Tunnels</strong> and click{" "}
                    <strong>Create Tunnel</strong>. One tunnel serves every app.
                  </p>
                  <dl className="facts">
                    <dt>Tunnel name</dt>
                    <dd>
                      <code>{setup.name}</code>
                    </dd>
                  </dl>
                </Step>
                <Step number={2} title="Copy its token" done={false}>
                  <p className="walk__text">
                    Under <strong>Install cloudflared connector</strong>, choose{" "}
                    <strong>Docker</strong> and copy the command. You need only
                    the long value after <code>--token</code>.
                  </p>
                  <p className="walk__note">
                    Don&apos;t run the command. Kamal runs a connector on each
                    server in step 5.
                  </p>
                </Step>
              </ol>
            </section>

            <section aria-labelledby="phase-git">
              <h2 id="phase-git" className="walk__phase">
                In Git{" "}
                <span className="walk__where">
                  {setup.project.repo_full_name}
                </span>
              </h2>
              <ol className="walk">
                <Step
                  number={3}
                  title="Save the token"
                  done={setup.token_saved}
                >
                  <p className="walk__text">
                    Set it on the{" "}
                    <Link href={`/secrets#project-${setup.project.id}`}>
                      Secrets
                    </Link>{" "}
                    page, and add the line below to <code>.kamal/secrets</code>{" "}
                    so Kamal can read it.
                  </p>
                  <dl className="facts">
                    <dt>Secret</dt>
                    <dd>
                      <code>{setup.secret_name}</code>
                    </dd>
                    <dt>.kamal/secrets</dt>
                    <dd>
                      <code>{setup.secrets_line}</code>
                    </dd>
                  </dl>
                </Step>
                <Step
                  number={4}
                  title="Add the connectors"
                  done={setup.in_config}
                >
                  <p className="walk__text">
                    Commit this as <code>{setup.config_path}</code>: one
                    connector on each of the{" "}
                    {pluralize(setup.hosts.length, "server")} picked on the
                    right. It runs only accessories, so Kamal never deploys an
                    app from it.
                  </p>
                  {gaps.map((c) => (
                    <AlertBox
                      key={c.app.id}
                      tone="warn"
                      title={`${c.app.name} isn't on every one of these servers`}
                    >
                      <p>
                        It&apos;s missing on {c.missing.join(", ")}. Add them to{" "}
                        <code>{c.config_path}</code> and deploy it before
                        routing it, or Cloudflare will send some of its requests
                        where kamal-proxy answers 404.
                      </p>
                    </AlertBox>
                  ))}
                  {setup.hosts.length > 0 ? (
                    <CodeBlock
                      code={setup.edge_config}
                      label={setup.config_path}
                    />
                  ) : (
                    <p className="walk__note">
                      Pick at least one server on the right. A connector config
                      needs a server to run on.
                    </p>
                  )}
                </Step>
              </ol>
            </section>

            <section aria-labelledby="phase-servers">
              <h2 id="phase-servers" className="walk__phase">
                On the servers
              </h2>
              <ol className="walk">
                <Step
                  number={5}
                  title="Start the connectors"
                  done={setup.running}
                >
                  <p className="walk__text">
                    Run this once, from a machine that can SSH to the servers,
                    with <code>{setup.secret_name}</code> in its environment.{" "}
                    <code>kamal deploy</code> doesn&apos;t start accessories.
                  </p>
                  <CodeBlock code={setup.boot_command} label="Terminal" />
                </Step>
              </ol>
            </section>

            <section aria-labelledby="phase-routes">
              <h2 id="phase-routes" className="walk__phase">
                In Cloudflare
              </h2>
              <ol className="walk">
                <Step number={6} title="Route each app's hostname" done={false}>
                  <p className="walk__text">
                    On the tunnel&apos;s <strong>Routes</strong> tab, add a{" "}
                    <strong>Published application</strong> for each hostname,
                    all to the same service URL. Cloudflare creates the DNS
                    records.
                  </p>
                  <dl className="facts">
                    <dt>Service URL</dt>
                    <dd>
                      <code>http://kamal-proxy:80</code>
                    </dd>
                    {served.map((c) => (
                      <Fragment key={c.app.id}>
                        <dt>{c.app.name}</dt>
                        <dd className="flex flex-wrap gap-s">
                          {c.hostnames.map((h) => (
                            <code key={h}>{h}</code>
                          ))}
                        </dd>
                      </Fragment>
                    ))}
                  </dl>
                  {served.length === 0 && (
                    <p className="walk__note">
                      No app runs on all of these servers yet, so none is ready
                      to route.
                    </p>
                  )}
                  <p className="walk__note">
                    Serving a hostname the app doesn&apos;t answer to? Set{" "}
                    <strong>HTTP Host Header</strong> to one it does, under{" "}
                    <strong>Additional application settings → HTTP</strong>.
                    Keep hostnames one level below the domain: Cloudflare&apos;s
                    free certificate covers <code>app.example.com</code>, not{" "}
                    <code>app.team.example.com</code>. Check each record under{" "}
                    <strong>DNS → Records</strong>; if one is missing, add a
                    proxied CNAME to{" "}
                    <code>&lt;tunnel ID&gt;.cfargotunnel.com</code>.
                  </p>
                </Step>
                <Step
                  number={7}
                  title="Check it"
                  done={setup.running && gaps.length === 0}
                >
                  <p className="walk__text">
                    The <Link href="/tunnels">Tunnels</Link> page shows every
                    connector <em>running</em> and no app missing from a
                    connector&apos;s server, and Cloudflare shows the tunnel as{" "}
                    <strong>Healthy</strong> with one replica per server.
                  </p>
                </Step>
              </ol>
            </section>
          </div>

          <aside className="split__aside">
            <form action="/tunnels/setup" method="get" className="panel">
              {setup.projects.length > 1 ? (
                <div className="field">
                  <label htmlFor="project">Project</label>
                  <select
                    id="project"
                    name="project"
                    defaultValue={setup.project.id}
                  >
                    {setup.projects.map((p) => (
                      <option key={p.id} value={p.id}>
                        {p.name}
                      </option>
                    ))}
                  </select>
                </div>
              ) : (
                <input type="hidden" name="project" value={setup.project.id} />
              )}
              <fieldset className="field">
                <legend>Connector servers</legend>
                {setup.candidates.map((s) => (
                  <label key={s.id} className="check">
                    <input
                      type="checkbox"
                      name="hosts"
                      value={s.hostname}
                      defaultChecked={setup.hosts.includes(s.hostname)}
                    />
                    <span>
                      <span className="mono txt-small">{s.name}</span>{" "}
                      <span className="txt-small txt-faint">
                        {pluralize(s.apps_count, "app")}
                      </span>
                    </span>
                  </label>
                ))}
                <p className="field__hint">
                  Every app the tunnel serves must run on all of these.
                </p>
              </fieldset>
              <button type="submit" className="btn">
                Show
              </button>
              <dl className="facts">
                <dt>Ready to route</dt>
                <dd>
                  {served.length ? (
                    served.map((c) => c.app.name).join(", ")
                  ) : (
                    <span className="txt-faint">none</span>
                  )}
                </dd>
                {gaps.length > 0 && (
                  <>
                    <dt>Not on all</dt>
                    <dd>{gaps.map((c) => c.app.name).join(", ")}</dd>
                  </>
                )}
                <dt>Token</dt>
                <dd>
                  {setup.token_saved ? (
                    <Badge tone="ok">set</Badge>
                  ) : (
                    <Badge>not set here</Badge>
                  )}
                </dd>
                <dt>Connectors</dt>
                <dd>
                  {setup.in_config ? (
                    <Badge
                      tone={
                        setup.connectors_running === setup.connectors_count
                          ? "ok"
                          : "warn"
                      }
                    >
                      {setup.connectors_running} of {setup.connectors_count}{" "}
                      running
                    </Badge>
                  ) : (
                    <span className="txt-faint">not in Git yet</span>
                  )}
                </dd>
              </dl>
            </form>
          </aside>
        </div>
      )}
    </>
  )
}
