import type { Metadata } from "next"
import { Disclosure } from "@/components/board"
import { CodeBlock } from "@/components/code-block"
import { Place } from "@/components/fleet"
import {
  AlertBox,
  Badge,
  EmptyState,
  PageHeader,
  Section,
  SectionHeader,
  SectionTitle,
} from "@/components/page"
import { pageData } from "@/lib/api/page"
import { api } from "@/lib/api/server"
import { ByHand, Propose } from "./propose"
import { Button, ButtonLink } from "@/components/ui/button"
import { Check, Field } from "@/components/ui/field"
import { PanelForm, Split, SplitAside, SplitMain } from "@/components/ui/split"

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
        <ButtonLink href="/tunnels">All tunnels</ButtonLink>
      </PageHeader>
      <Split>
        <SplitMain>
          {!change.changed ? (
            <EmptyState title="Nothing to change yet" icon="tunnels">
              <p>
                Tick a server on the right to add a connector there, or untick
                one to remove it. The preview shows here.
              </p>
            </EmptyState>
          ) : (
            <>
              <Section aria-labelledby="section-changes">
                <SectionHeader>
                  <SectionTitle id="section-changes">Changes</SectionTitle>
                </SectionHeader>
                <ul className="flex flex-col gap-2">
                  {change.added.map((h) => (
                    <li key={h} className="flex items-center gap-2">
                      <Badge tone="ok">+ add</Badge>
                      <span className="font-mono text-xs">{h}</span>
                    </li>
                  ))}
                  {change.removed.map((h) => (
                    <li key={h} className="flex items-center gap-2">
                      <Badge tone="bad">− remove</Badge>
                      <span className="font-mono text-xs">{h}</span>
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
              </Section>
              {ready && (
                <Propose
                  project={tunnel.project.id}
                  secret={tunnel.secret_name}
                  hosts={change.hosts}
                  direct={direct}
                >
                  <Section aria-labelledby="section-by-hand">
                    <SectionHeader>
                      <SectionTitle id="section-by-hand">By hand</SectionTitle>
                    </SectionHeader>
                    <ByHand
                      change={{ ...change, secret_name: tunnel.secret_name }}
                      direct={direct}
                    />
                  </Section>
                  {change.content && (
                    <Disclosure summary={`${change.path} after the change`}>
                      <CodeBlock code={change.content} label={change.path} />
                    </Disclosure>
                  )}
                </Propose>
              )}
            </>
          )}
        </SplitMain>
        <SplitAside>
          <PanelForm action="/tunnels/connectors" method="get">
            <input type="hidden" name="project" value={tunnel.project.id} />
            <input type="hidden" name="secret" value={tunnel.secret_name} />
            <Field
              as="fieldset"
              label="Connector servers"
              name="hosts"
              hint="Every app the tunnel serves must run on all of these."
            >
              {change.candidates.map((s) => (
                <Check key={s.id}>
                  <input
                    type="checkbox"
                    name="hosts"
                    value={s.hostname}
                    defaultChecked={change.hosts.includes(s.hostname)}
                  />
                  <span>
                    <span className="font-mono text-xs">{s.name}</span>
                    {change.current.includes(s.hostname) && (
                      <>
                        {" "}
                        <Badge>now</Badge>
                      </>
                    )}
                    <span className="block text-xs text-ink-faint">
                      <Place server={s} />
                    </span>
                  </span>
                </Check>
              ))}
            </Field>
            <Button type="submit">Preview</Button>
          </PanelForm>
        </SplitAside>
      </Split>
    </>
  )
}
