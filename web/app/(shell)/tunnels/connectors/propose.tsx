"use client"

import { useActionState } from "react"
import { CodeBlock } from "@/components/code-block"
import { AlertBox, PageHeader } from "@/components/page"
import { Step } from "@/components/tunnels"
import { proposeConnectors, type ConnectorState } from "./actions"
import { Button, buttonClass } from "@/components/ui/button"

type Commands = {
  remove_commands: string[]
  boot_commands: string[]
  secret_name: string
}

export function ByHand({
  change,
  direct,
}: {
  change: Commands
  direct: boolean
}) {
  return (
    <ol className="walk">
      {change.remove_commands.length > 0 && (
        <Step
          number={1}
          title={
            direct
              ? "Stop the dropped connectors"
              : "Before merging, stop the dropped connectors"
          }
          done={false}
        >
          <p className="walk__text">
            {direct
              ? "Run this from a checkout from before the commit: Kamal no longer knows them after it."
              : "Once the pull request is merged, Kamal no longer knows them."}
          </p>
          <CodeBlock
            code={change.remove_commands.join("\n")}
            label="Terminal"
          />
        </Step>
      )}
      {change.boot_commands.length > 0 && (
        <Step
          number={change.remove_commands.length > 0 ? 2 : 1}
          title={`After ${direct ? "the commit" : "merging"}, start the new ones`}
          done={false}
        >
          <p className="walk__text">
            With <code>{change.secret_name}</code> in the environment. Each
            should register four connections, and Cloudflare lists it under its
            server&apos;s name.
          </p>
          <CodeBlock code={change.boot_commands.join("\n")} label="Terminal" />
        </Step>
      )}
    </ol>
  )
}

const initial: ConnectorState = {}

// The button that proposes the change, and what it became.
export function Propose({
  project,
  secret,
  hosts,
  direct,
  children,
}: {
  project: number
  secret: string
  hosts: string[]
  direct: boolean
  children: React.ReactNode
}) {
  const [state, action, pending] = useActionState(
    proposeConnectors.bind(null, project, secret, hosts),
    initial,
  )
  if (state.proposed) {
    const p = state.proposed.proposal
    return (
      <>
        <PageHeader
          title={`Connector change ${p.direct ? "committed" : "ready for review"}`}
          meta={`Tunnel ${state.proposed.tunnel_name} in ${state.proposed.path}. The Tunnels page shows the new connectors once ${p.direct ? "the project syncs" : "the pull request is merged"} and they start.`}
        >
          <a href={p.url} className={buttonClass("primary")}>
            {p.direct ? "View commit" : `Open pull request #${p.number}`}
          </a>
        </PageHeader>
        <section className="section" aria-labelledby="section-still">
          <div className="section__header">
            <h2 id="section-still" className="section__title">
              Still to do by hand
            </h2>
          </div>
          <ByHand change={state.proposed} direct={p.direct} />
        </section>
      </>
    )
  }
  return (
    <>
      {state.error && (
        <AlertBox tone="bad">
          <p>{state.error}</p>
        </AlertBox>
      )}
      {state.problems && (
        <AlertBox tone="bad" title="Meridian can't make this change">
          <ul>
            {state.problems.map((p) => (
              <li key={p}>{p}</li>
            ))}
          </ul>
        </AlertBox>
      )}
      <form action={action} className="inline">
        <Button type="submit" variant="primary" disabled={pending}>
          {direct ? "Commit the change" : "Open a pull request"}
        </Button>
      </form>
      {children}
    </>
  )
}
