import type { Metadata } from "next"
import Link from "next/link"
import { AutoRefresh } from "@/components/auto-refresh"
import { CodeBlock } from "@/components/code-block"
import { ConfirmButton } from "@/components/confirm-button"
import { Badge, PageHeader, TimeAgo, TitledSection } from "@/components/page"
import { agentAccessories } from "@/lib/agent-install"
import { pageData } from "@/lib/api/page"
import { api } from "@/lib/api/server"
import { pluralize } from "@/lib/text"
import { revokeToken } from "./actions"
import { TokenForm } from "./token-form"

export const metadata: Metadata = { title: "Agents · Meridian" }

export default async function AgentsPage() {
  const list = pageData(await (await api()).GET("/api/agent_tokens"), "/agents")
  const { tokens, silent, never } = list
  return (
    <>
      <AutoRefresh />
      <PageHeader
        title="Agents"
        meta="Each server runs an agent that reports its containers to Meridian. It needs a token to report, and revoking the token stops it."
      />

      <div className="split">
        <section
          className="section split__main"
          aria-labelledby="section-install"
        >
          <div className="section__header">
            <h2 id="section-install" className="section__title">
              Install
            </h2>
          </div>
          <p className="txt-muted">
            Add the agent to a Kamal config that reaches every host, as two
            accessories under <code>accessories:</code>. It only connects out to
            Meridian, and reads Docker through a proxy that allows nothing but
            reading containers: listing, inspecting, stats and logs.
          </p>
          <p className="txt-muted">
            Replace <code>SERVICE</code> with the config&apos;s service, and{" "}
            <code>REGION</code> and <code>PROVIDER</code> with your labels.{" "}
            <code>roles: [ web ]</code> runs them on the web hosts only: list
            every role that should report, or name the hosts with{" "}
            <code>hosts:</code>.
          </p>
          <CodeBlock code={agentAccessories(list)} label="config/deploy.yml" />
        </section>

        <div className="split__aside">
          <div className="card">
            <div className="card__header">Connect a server</div>
            <div className="card__body">
              <ol className="list-numbered txt-muted">
                <li>Create a token.</li>
                <li>
                  Put it in <code>.kamal/secrets</code> as{" "}
                  <code>MERIDIAN_TOKEN</code>.
                </li>
                <li>
                  Once per host, create the <code>meridian</code> network the
                  two share:{" "}
                  <code>
                    kamal server exec &quot;docker network inspect meridian
                    &gt;/dev/null 2&gt;&amp;1 || docker network create
                    meridian&quot;
                  </code>
                  .
                </li>
                <li>
                  Run <code>kamal accessory boot meridian_docker</code>, then{" "}
                  <code>meridian_agent</code>.
                </li>
              </ol>
              <TokenForm />
            </div>
          </div>
        </div>
      </div>

      <TitledSection title="Tokens" count={tokens.length}>
        <div className="table-wrap">
          <table className="table">
            <thead>
              <tr>
                <th scope="col">Label</th>
                <th scope="col">Server</th>
                <th scope="col">Last used</th>
                <th scope="col" className="table__end">
                  <span className="sr-only">Actions</span>
                </th>
              </tr>
            </thead>
            <tbody>
              {tokens.map((token) => (
                <tr key={token.id}>
                  <th scope="row" className="nowrap">
                    <span className="mono txt-small">{token.label}</span>
                    {token.fleet && (
                      <>
                        {" "}
                        <Badge>fleet</Badge>
                      </>
                    )}
                  </th>
                  <td className="nowrap">
                    {token.server ? (
                      <Link
                        href={`/servers/${token.server.id}`}
                        className="mono txt-small"
                      >
                        {token.server.name}
                      </Link>
                    ) : (
                      <span className="txt-faint">
                        {token.fleet ? "many" : "binds on first contact"}
                      </span>
                    )}
                  </td>
                  <td className="nowrap">
                    {token.revoked_at ? (
                      <Badge tone="bad">revoked</Badge>
                    ) : (
                      <TimeAgo time={token.last_used_at} />
                    )}
                  </td>
                  <td className="table__end">
                    {!token.revoked_at && (
                      <form action={revokeToken.bind(null, token.id)}>
                        <ConfirmButton
                          message={`Revoke “${token.label}”? Agents using it stop reporting.`}
                          className="btn btn--small btn--plain btn--danger"
                        >
                          Revoke
                        </ConfirmButton>
                      </form>
                    )}
                  </td>
                </tr>
              ))}
              {tokens.length === 0 && (
                <tr>
                  <td colSpan={4} className="table__empty">
                    No tokens yet. Create one to connect the first server.
                  </td>
                </tr>
              )}
            </tbody>
          </table>
        </div>
      </TitledSection>

      <TitledSection title="Silent agents" count={silent.length}>
        <p className="txt-small txt-muted">
          Agents that haven&apos;t reported for three of their intervals, and at
          least 45 seconds.
        </p>
        <div className="table-wrap">
          <table className="table">
            <thead>
              <tr>
                <th scope="col">Server</th>
                <th scope="col">Last seen</th>
                <th scope="col">Agent</th>
              </tr>
            </thead>
            <tbody>
              {silent.map((server) => (
                <tr key={server.id}>
                  <th scope="row">
                    <Link
                      href={`/servers/${server.id}`}
                      className="mono txt-small"
                    >
                      {server.name}
                    </Link>
                  </th>
                  <td>
                    <TimeAgo time={server.last_seen_at} />
                  </td>
                  <td className="mono txt-small">{server.agent_version}</td>
                </tr>
              ))}
              {silent.length === 0 && (
                <tr>
                  <td colSpan={3} className="table__empty">
                    Every agent is reporting.
                  </td>
                </tr>
              )}
            </tbody>
          </table>
        </div>
        {never.length > 0 && (
          <p className="txt-small txt-muted">
            No agent has ever reported from {pluralize(never.length, "server")}:{" "}
            {never.slice(0, 20).map((server, i) => (
              <span key={server.id}>
                {i > 0 && ", "}
                <Link href={`/servers/${server.id}`}>{server.name}</Link>
              </span>
            ))}
            {never.length > 20 && "…"}
          </p>
        )}
      </TitledSection>
    </>
  )
}
