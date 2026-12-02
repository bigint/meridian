import type { Metadata } from "next"
import Link from "next/link"
import { Disclosure } from "@/components/board"
import { CodeBlock } from "@/components/code-block"
import { Place } from "@/components/fleet"
import { AlertBox, Badge, EmptyState, PageHeader } from "@/components/page"
import { pageData } from "@/lib/api/page"
import { api } from "@/lib/api/server"
import { ByHand, Propose } from "./propose"

export const metadata: Metadata = { title: "Edit connectors · Meridian" }

function list(value: string | string[] | undefined): string[] {
  return (Array.isArray(value) ? value : value ? [value] : []).filter(Boolean)
}

export default async function ConnectorsPage({
  searchParams,
}: {
  searchParams: Promise<{
    project?: string | string[]
    secret?: string | string[]
    hosts?: string | string[]
    "hosts[]"?: string | string[]
  }>
}) {
  const raw = await searchParams
  const project = Number(list(raw.project)[0])
  const secret = list(raw.secret)[0] ?? ""
  const hosts = [...list(raw.hosts), ...list(raw["hosts[]"])]
  const path = `/tunnels/connectors?project=${project}&secret=${encodeURIComponent(secret)}`
  const change = pageData(
    await (
      await api()
    ).GET("/api/tunnels/connectors", {
      params: {
        query: {
          project: Number.isSafeInteger(project) ? project : 0,
          secret,
          hosts: hosts.length ? hosts : undefined,
        },
      },
    }),
    path,
  )
  const tunnel = change.tunnel
  const ready = change.changed && change.problems.length === 0
  const gaps = change.coverage.filter((c) => c.partial)
  const direct = tunnel.project.direct_commits
  return (
    <>
      <PageHeader
        title="Edit connectors"
        meta={`Cloudflare Tunnel ${tunnel.name}: which servers run a connector, in ${change.path}. Meridian proposes the change to ${tunnel.project.repo_full_name}; routes and the token stay in Cloudflare.`}
      >
        <Link href="/tunnels" className="btn">
          All tunnels
        </Link>
      </PageHeader>
      <div className="split">
        <div className="split__main">
          {!change.changed ? (
            <EmptyState title="Nothing to change yet" icon="tunnels">
              <p>
                Tick a server on the right to add a connector there, or untick
                one to remove it. The preview shows here.
              </p>
            </EmptyState>
          ) : (
            <>
              <section className="section" aria-labelledby="section-changes">
                <div className="section__header">
                  <h2 id="section-changes" className="section__title">
                    Changes
                  </h2>
                </div>
                <ul className="gap-s flex-col">
                  {change.added.map((h) => (
                    <li key={h} className="gap-s flex items-center">
                      <Badge tone="ok">+ add</Badge>
                      <span className="mono txt-small">{h}</span>
                    </li>
                  ))}
                  {change.removed.map((h) => (
                    <li key={h} className="gap-s flex items-center">
                      <Badge tone="bad">− remove</Badge>
                      <span className="mono txt-small">{h}</span>
                    </li>
                  ))}
                </ul>
                {gaps.map((c) => (
                  <AlertBox
                    key={c.app.id}
                    tone="warn"
                    title={`${c.app.name} wouldn't be on every connector's server`}
                  >
                    <p>
                      It&apos;s missing on {c.missing.join(", ")}. If its
                      hostname is routed through this tunnel, Cloudflare could
                      send its requests there, where kamal-proxy answers 404.
                    </p>
                  </AlertBox>
                ))}
                {!ready && (
                  <AlertBox tone="bad" title="Meridian can't make this change">
                    <ul>
                      {change.problems.map((p) => (
                        <li key={p}>{p}</li>
                      ))}
                    </ul>
                  </AlertBox>
                )}
              </section>
              {ready && (
                <Propose
                  project={tunnel.project.id}
                  secret={tunnel.secret_name}
                  hosts={change.hosts}
                  direct={direct}
                >
                  <section
                    className="section"
                    aria-labelledby="section-by-hand"
                  >
                    <div className="section__header">
                      <h2 id="section-by-hand" className="section__title">
                        By hand
                      </h2>
                    </div>
                    <ByHand
                      change={{ ...change, secret_name: tunnel.secret_name }}
                      direct={direct}
                    />
                  </section>
                  {change.content && (
                    <Disclosure summary={`${change.path} after the change`}>
                      <CodeBlock code={change.content} label={change.path} />
                    </Disclosure>
                  )}
                </Propose>
              )}
            </>
          )}
        </div>
        <aside className="split__aside">
          <form action="/tunnels/connectors" method="get" className="panel">
            <input type="hidden" name="project" value={tunnel.project.id} />
            <input type="hidden" name="secret" value={tunnel.secret_name} />
            <fieldset className="field">
              <legend>Connector servers</legend>
              {change.candidates.map((s) => (
                <label key={s.id} className="check">
                  <input
                    type="checkbox"
                    name="hosts"
                    value={s.hostname}
                    defaultChecked={change.hosts.includes(s.hostname)}
                  />
                  <span>
                    <span className="mono txt-small">{s.name}</span>
                    {change.current.includes(s.hostname) && (
                      <>
                        {" "}
                        <Badge>now</Badge>
                      </>
                    )}
                    <span className="txt-small txt-faint block">
                      <Place server={s} />
                    </span>
                  </span>
                </label>
              ))}
              <p className="field__hint">
                Every app the tunnel serves must run on all of these.
              </p>
            </fieldset>
            <button type="submit" className="btn">
              Preview
            </button>
          </form>
        </aside>
      </div>
    </>
  )
}
