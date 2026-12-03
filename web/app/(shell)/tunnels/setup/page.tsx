import type { Metadata } from "next"
import Link from "next/link"
import { Fragment } from "react"
import { CodeBlock } from "@/components/code-block"
import { AlertBox, Badge, EmptyState, PageHeader } from "@/components/page"
import { Phase, Step, StepNote, StepText, Walk } from "@/components/tunnels"
import { pageData } from "@/lib/api/page"
import { api } from "@/lib/api/server"
import { pluralize } from "@/lib/text"
import { Button, ButtonLink } from "@/components/ui/button"
import { Check, Field } from "@/components/ui/field"
import { Facts } from "@/components/ui/facts"
import { PanelForm, Split, SplitAside, SplitMain } from "@/components/ui/split"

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
  // A nodes project runs one connector on every node, beside the apps whose
  // roles list "*".
  const nodes = setup.project?.deploy_mode === "nodes"
  return (
    <>
      <PageHeader
        title="Set up a tunnel"
        meta={
          nodes
            ? "One Cloudflare Tunnel for every app: a connector on every node, no open ports, and HTTPS from Cloudflare."
            : "One Cloudflare Tunnel for every app: a connector on each server, no open ports, and HTTPS from Cloudflare."
        }
      >
        <ButtonLink href="/tunnels">All tunnels</ButtonLink>
      </PageHeader>

      {!setup.project ? (
        <EmptyState title="No projects yet" icon="projects">
          <p>
            Add a project first. A tunnel serves apps Meridian already knows
            from Git.
          </p>
        </EmptyState>
      ) : (
        <Split>
          <SplitMain>
            <section aria-labelledby="phase-cloudflare">
              <Phase id="phase-cloudflare">In Cloudflare</Phase>
              <Walk>
                <Step number={1} title="Create the tunnel" done={false}>
                  <StepText>
                    Open <strong>Networking → Tunnels</strong> and click{" "}
                    <strong>Create Tunnel</strong>. One tunnel serves every app.
                  </StepText>
                  <Facts className="my-1">
                    <dt>Tunnel name</dt>
                    <dd>
                      <code>{setup.name}</code>
                    </dd>
                  </Facts>
                </Step>
                <Step number={2} title="Copy its token" done={false}>
                  <StepText>
                    Under <strong>Install cloudflared connector</strong>, choose{" "}
                    <strong>Docker</strong> and copy the command. You need only
                    the long value after <code>--token</code>.
                  </StepText>
                  <StepNote>
                    {nodes
                      ? "Don't run the command. Every node runs a connector in step 5."
                      : "Don't run the command. Kaji runs a connector on each server in step 5."}
                  </StepNote>
                </Step>
              </Walk>
            </section>

            <section aria-labelledby="phase-git">
              <Phase id="phase-git" where={setup.project.repo_full_name}>
                In Git
              </Phase>
              <Walk>
                <Step
                  number={3}
                  title="Save the token"
                  done={setup.token_saved}
                >
                  <StepText>
                    Set it on the{" "}
                    <Link href={`/secrets#project-${setup.project.id}`}>
                      Secrets
                    </Link>{" "}
                    page.{" "}
                    {nodes
                      ? "Every node reads it from Meridian, as it reads every secret."
                      : "Step 5 reads it from your environment, as Kaji reads every secret."}
                  </StepText>
                  <Facts className="my-1">
                    <dt>Secret</dt>
                    <dd>
                      <code>{setup.secret_name}</code>
                    </dd>
                  </Facts>
                </Step>
                <Step
                  number={4}
                  title="Add the connectors"
                  done={setup.in_config}
                >
                  <StepText>
                    Commit this as <code>{setup.config_path}</code>:{" "}
                    {nodes ? (
                      "one connector on every node."
                    ) : (
                      <>
                        one connector on each of the{" "}
                        {pluralize(setup.hosts.length, "server")} picked on the
                        right.
                      </>
                    )}{" "}
                    It runs only accessories, so Kaji never deploys an app from
                    it.
                  </StepText>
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
                        where Torii answers 404.
                      </p>
                    </AlertBox>
                  ))}
                  {setup.hosts.length > 0 ? (
                    <CodeBlock
                      code={setup.edge_config}
                      label={setup.config_path}
                    />
                  ) : (
                    <StepNote>
                      Pick at least one server on the right. A connector config
                      needs a server to run on.
                    </StepNote>
                  )}
                </Step>
              </Walk>
            </section>

            <section aria-labelledby="phase-servers">
              <Phase id="phase-servers">On the servers</Phase>
              <Walk>
                <Step
                  number={5}
                  title="Start the connectors"
                  done={setup.running}
                >
                  {nodes ? (
                    <StepText>
                      Every node starts its connector once its apps are running.
                    </StepText>
                  ) : (
                    <>
                      <StepText>
                        Run this once, from a machine that can SSH to the
                        servers, with <code>{setup.secret_name}</code> in its
                        environment. <code>kaji deploy</code> doesn&apos;t start
                        accessories.
                      </StepText>
                      <CodeBlock
                        code={setup.boot_commands.join("\n")}
                        label="Terminal"
                      />
                    </>
                  )}
                </Step>
              </Walk>
            </section>

            <section aria-labelledby="phase-routes">
              <Phase id="phase-routes">In Cloudflare</Phase>
              <Walk>
                <Step number={6} title="Route each app's hostname" done={false}>
                  <StepText>
                    On the tunnel&apos;s <strong>Routes</strong> tab, add a{" "}
                    <strong>Published application</strong> for each hostname,
                    all to the same service URL. Cloudflare creates the DNS
                    records.
                  </StepText>
                  <Facts className="my-1">
                    <dt>Service URL</dt>
                    <dd>
                      <code>http://torii:80</code>
                    </dd>
                    {served.map((c) => (
                      <Fragment key={c.app.id}>
                        <dt>{c.app.name}</dt>
                        <dd className="flex flex-wrap gap-2">
                          {c.hostnames.map((h) => (
                            <code key={h}>{h}</code>
                          ))}
                        </dd>
                      </Fragment>
                    ))}
                  </Facts>
                  {served.length === 0 && (
                    <StepNote>
                      {nodes
                        ? "No app has a hostname yet, so none is ready to route."
                        : "No app runs on all of these servers yet, so none is ready to route."}
                    </StepNote>
                  )}
                  <StepNote>
                    Serving a hostname the app doesn&apos;t answer to? Set{" "}
                    <strong>HTTP Host Header</strong> to one it does, under{" "}
                    <strong>Additional application settings → HTTP</strong>.
                    Keep hostnames one level below the domain: Cloudflare&apos;s
                    free certificate covers <code>app.example.com</code>, not{" "}
                    <code>app.team.example.com</code>. Check each record under{" "}
                    <strong>DNS → Records</strong>; if one is missing, add a
                    proxied CNAME to{" "}
                    <code>&lt;tunnel ID&gt;.cfargotunnel.com</code>.
                  </StepNote>
                </Step>
                <Step
                  number={7}
                  title="Check it"
                  done={setup.running && gaps.length === 0}
                >
                  <StepText>
                    The <Link href="/tunnels">Tunnels</Link> page shows every
                    connector <em>running</em> and no app missing from a
                    connector&apos;s server, and Cloudflare shows the tunnel as{" "}
                    <strong>Healthy</strong> with one replica per{" "}
                    {nodes ? "node" : "server"}.
                  </StepText>
                </Step>
              </Walk>
            </section>
          </SplitMain>

          <SplitAside>
            <PanelForm action="/tunnels/setup" method="get">
              {setup.projects.length > 1 ? (
                <Field label="Project" name="project">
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
                </Field>
              ) : (
                <input type="hidden" name="project" value={setup.project.id} />
              )}
              {nodes ? (
                <p className="text-sm text-ink-muted">
                  Every node runs a connector, beside each app whose roles list{" "}
                  <code>{'"*"'}</code>.
                </p>
              ) : (
                <Field
                  as="fieldset"
                  label="Connector servers"
                  name="hosts"
                  hint="Every app the tunnel serves must run on all of these."
                >
                  {setup.candidates.map((s) => (
                    <Check key={s.id}>
                      <input
                        type="checkbox"
                        name="hosts"
                        value={s.hostname}
                        defaultChecked={setup.hosts.includes(s.hostname)}
                      />
                      <span>
                        <span className="font-mono text-xs">{s.name}</span>{" "}
                        <span className="text-xs text-ink-faint">
                          {pluralize(s.apps_count, "app")}
                        </span>
                      </span>
                    </Check>
                  ))}
                </Field>
              )}
              <Button type="submit">Show</Button>
              <Facts>
                <dt>Ready to route</dt>
                <dd>
                  {served.length ? (
                    served.map((c) => c.app.name).join(", ")
                  ) : (
                    <span className="text-ink-faint">none</span>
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
                    <span className="text-ink-faint">not in Git yet</span>
                  )}
                </dd>
              </Facts>
            </PanelForm>
          </SplitAside>
        </Split>
      )}
    </>
  )
}
