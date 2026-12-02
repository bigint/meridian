import Link from "next/link"
import { ConfirmButton } from "@/components/confirm-button"
import { Badge, TimeAgo } from "@/components/page"
import type { components } from "@/lib/api/schema"
import { deployApp, redeploy } from "../actions"
import { Field, Fields } from "@/components/ui/field"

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
    <div className="card">
      <div className="card__header">
        <span className="gap-s flex min-w-0 flex-wrap items-center">
          <Badge tone={tone}>{deploy.state_label}</Badge>
          <span>{heading(deploy)}</span>
        </span>
        <span className="txt-small txt-muted nowrap">
          <TimeAgo time={deploy.created_at} />
        </span>
      </div>
      <div className="card__meta">
        <span>By {deploy.requested_by}</span>
        <span>
          Commit{" "}
          <a href={deploy.commit_url} className="mono link">
            {deploy.commit_sha.slice(0, 7)}
          </a>
        </span>
        {deploy.ci_url && (
          <a
            href={deploy.ci_url}
            className="link"
            target="_blank"
            rel="noopener"
          >
            CI run ↗
          </a>
        )}
      </div>
      <ul>
        {deploy.progress.map((p) => (
          <li key={p.server_id} className="row">
            <Link
              href={`/servers/${p.server_id}`}
              className="mono txt-small nowrap"
              data-tooltip={p.name}
            >
              {p.short_name}
            </Link>
            <span className="row__trail row__trail--shrink ml-auto">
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
            </span>
          </li>
        ))}
      </ul>
    </div>
  )
}

// Deploy, redeploy and the current deploy.
export function DeployPanel({ app }: { app: AppDetail }) {
  const versions = [...new Set(app.releases.map((r) => r.version))]
  return (
    <>
      <section className="section" aria-labelledby="ship-heading">
        <div className="section__header">
          <h2 id="ship-heading" className="section__title">
            Ship a version
          </h2>
        </div>
        <div className="card">
          <div className="card__body">
            <form action={deployApp.bind(null, app.id)}>
              <Fields>
                <Field
                  label="Version"
                  hint={
                    <>
                      A past release or a new image tag. Meridian commits it to{" "}
                      <code>{app.version_file}</code>, and CI runs{" "}
                      <code>kamal deploy</code>.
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
                    className="mono"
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
                    message={`Run the deploy workflow again for the version in ${app.version_file}? Use this after rotating a secret.`}
                  >
                    Redeploy
                  </ConfirmButton>
                </form>
              </>
            )}
          </div>
        </div>
      </section>

      <section className="section" aria-labelledby="deploy-heading">
        <div className="section__header">
          <h2 id="deploy-heading" className="section__title">
            Current deploy
          </h2>
        </div>
        {app.current_deploy ? (
          <Progress deploy={app.current_deploy} />
        ) : (
          <p className="txt-muted">No deploys through Meridian yet.</p>
        )}
      </section>
    </>
  )
}
