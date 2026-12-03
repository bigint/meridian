import Link from "next/link"
import { ConfirmButton } from "@/components/confirm-button"
import {
  Badge,
  Section,
  SectionHeader,
  SectionTitle,
  TimeAgo,
} from "@/components/page"
import type { components } from "@/lib/api/schema"
import { deployApp, redeploy } from "../actions"
import { deployer, versionChoices } from "@/lib/nodes"
import { Field, Fields } from "@/components/ui/field"
import { Card, CardHeader, CardBody, CardMeta } from "@/components/ui/card"
import { Row, RowTrail } from "@/components/ui/row"

type AppDetail = components["schemas"]["AppDetail"]
type DeployInfo = components["schemas"]["DeployInfo"]

// The version pattern for <input pattern>: a Docker image tag.
const VERSION_PATTERN = "\\w[\\w.\\-]{0,127}"

function heading(deploy: DeployInfo) {
  const verb =
    { rollback: "Rollback to", redeploy: "Redeploy of" }[deploy.kind] ??
    "Deploy of"
  return (
    <>
      {verb}{" "}
      <code data-tooltip={deploy.version}>{deploy.version.slice(0, 12)}</code>
    </>
  )
}

function Progress({ deploy }: { deploy: DeployInfo }) {
  const tone = deploy.tone === "info" ? undefined : deploy.tone
  return (
    <Card>
      <CardHeader>
        <span className="flex min-w-0 flex-wrap items-center gap-2">
          <Badge tone={tone}>{deploy.state_label}</Badge>
          <span>{heading(deploy)}</span>
        </span>
        <span className="text-xs whitespace-nowrap text-ink-muted">
          <TimeAgo time={deploy.created_at} />
        </span>
      </CardHeader>
      <CardMeta>
        <span>By {deploy.requested_by}</span>
        <span>
          Commit{" "}
          <a
            href={deploy.commit_url}
            className="font-mono text-accent hover:underline"
          >
            {deploy.commit_sha.slice(0, 7)}
          </a>
        </span>
        {deploy.ci_url && (
          <a
            href={deploy.ci_url}
            className="text-accent hover:underline"
            target="_blank"
            rel="noopener"
          >
            CI run ↗
          </a>
        )}
      </CardMeta>
      <ul>
        {deploy.progress.map((p) => (
          <Row key={p.server_id}>
            <Link
              href={`/servers/${p.server_id}`}
              className="font-mono text-xs whitespace-nowrap"
              data-tooltip={p.name}
            >
              {p.short_name}
            </Link>
            <RowTrail shrink className="ml-auto">
              <code
                className="truncate"
                data-tooltip={p.versions.join(", ") || undefined}
              >
                {p.versions.map((v) => v.slice(0, 12)).join(", ") || "–"}
              </code>{" "}
              {p.done ? (
                <Badge tone="ok" tooltip={deploy.version}>
                  ✓ Running {deploy.version.slice(0, 12)}
                </Badge>
              ) : (
                <Badge>… Waiting</Badge>
              )}
            </RowTrail>
          </Row>
        ))}
      </ul>
    </Card>
  )
}

// Deploy, redeploy and the current deploy.
export function DeployPanel({ app }: { app: AppDetail }) {
  const versions = versionChoices(
    app.builds,
    app.releases.map((r) => r.version),
  )
  const who = deployer(app.deploy_mode)
  return (
    <>
      <Section aria-labelledby="ship-heading">
        <SectionHeader>
          <SectionTitle id="ship-heading">Ship a version</SectionTitle>
        </SectionHeader>
        <Card>
          <CardBody>
            <form action={deployApp.bind(null, app.id)}>
              <Fields>
                <Field
                  label="Version"
                  hint={
                    <>
                      A past release or a new image tag. Meridian commits it to{" "}
                      <code>{app.version_file}</code>, and {who.deploys}{" "}
                      <code>kaji deploy</code>.
                    </>
                  }
                  name="version"
                >
                  <input
                    type="text"
                    id="version"
                    name="version"
                    list={`versions-${app.id}`}
                    required
                    pattern={VERSION_PATTERN}
                    autoComplete="off"
                    placeholder={app.release?.version}
                    className="font-mono"
                  />
                  <datalist id={`versions-${app.id}`}>
                    {versions.map((v) => (
                      <option key={v} value={v} />
                    ))}
                  </datalist>
                </Field>
                <div>
                  <ConfirmButton
                    variant="primary"
                    message={`Commit this version to ${app.version_file}?`}
                  >
                    Deploy
                  </ConfirmButton>
                </div>
              </Fields>
            </form>
            {app.version_path && app.release && (
              <>
                <hr />
                <form action={redeploy.bind(null, app.id)} className="inline">
                  <ConfirmButton
                    size="small"
                    message={who.redeploy(app.version_file)}
                  >
                    Redeploy
                  </ConfirmButton>
                </form>
              </>
            )}
          </CardBody>
        </Card>
      </Section>

      <Section aria-labelledby="deploy-heading">
        <SectionHeader>
          <SectionTitle id="deploy-heading">Current deploy</SectionTitle>
        </SectionHeader>
        {app.current_deploy ? (
          <Progress deploy={app.current_deploy} />
        ) : (
          <p className="text-ink-muted">No deploys through Meridian yet.</p>
        )}
      </Section>
    </>
  )
}
