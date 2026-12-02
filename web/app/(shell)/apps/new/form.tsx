"use client"

import { useActionState } from "react"
import { CodeBlock } from "@/components/code-block"
import { ErrorSummary, FieldErrors } from "@/components/form-errors"
import { AlertBox, PageHeader } from "@/components/page"
import type { components } from "@/lib/api/schema"
import { proposeApp, type DraftState } from "./actions"
import { Button, ButtonLink, buttonClass } from "@/components/ui/button"

type Form = components["schemas"]["NewAppForm"]

const labels: Record<string, string> = {
  project: "Project",
  service: "Service",
  source_repo: "Source repo",
  kind: "Kind",
  hostname: "Hostname",
  label_selector: "Label selector",
  destination: "Destination",
  app_port: "App port",
  registry: "Registry",
  version: "Version",
}

const initial: DraftState = {}

export function NewAppForm({
  form,
  projectId,
}: {
  form: Form
  projectId?: number
}) {
  const [state, action, pending] = useActionState(proposeApp, initial)
  if (state.proposed) return <Proposed proposed={state.proposed} />
  const v = state.values ?? {}
  const chosen = (v.server_ids ?? "").split(",").filter(Boolean)
  return (
    <>
      <PageHeader
        title="New app"
        meta="Meridian writes a Kamal config from a template, checks it with Kamal, and opens a pull request on the infra repository. Nothing runs until it is merged."
      />
      <form action={action} className="stack-l">
        {state.error && (
          <AlertBox tone="bad">
            <p>{state.error}</p>
          </AlertBox>
        )}
        <ErrorSummary errors={state.errors} labels={labels} />
        <div className="grid-2">
          <div className="card">
            <div className="card__header">The app</div>
            <div className="card__body">
              <div className="field">
                <label htmlFor="project_id">Infra repository</label>
                <select
                  id="project_id"
                  name="project_id"
                  defaultValue={
                    v.project_id ??
                    String(projectId ?? form.projects[0]?.id ?? "")
                  }
                >
                  {form.projects.map((p) => (
                    <option key={p.id} value={p.id}>
                      {p.name} ({p.repo_full_name})
                    </option>
                  ))}
                </select>
                <FieldErrors errors={state.errors} name="project" />
              </div>
              <div className="field">
                <label htmlFor="service">Name</label>
                <input
                  type="text"
                  id="service"
                  name="service"
                  required
                  placeholder="shop"
                  pattern="[a-z0-9][a-z0-9_\-]*"
                  defaultValue={v.service}
                />
                <p className="field__hint">
                  Kamal&apos;s <code>service</code>. Lowercase.
                </p>
                <FieldErrors errors={state.errors} name="service" />
              </div>
              <div className="field">
                <label htmlFor="source_repo">Source repository</label>
                <input
                  type="text"
                  id="source_repo"
                  name="source_repo"
                  required
                  placeholder="acme/shop"
                  defaultValue={v.source_repo}
                />
                <p className="field__hint">
                  Where the app&apos;s code and Dockerfile live.
                </p>
                <FieldErrors errors={state.errors} name="source_repo" />
              </div>
              <fieldset className="field">
                <legend>Kind</legend>
                <div className="gap-s flex-col">
                  {form.kinds.map((k) => (
                    <label key={k.kind} className="check items-center">
                      <input
                        type="radio"
                        name="kind"
                        value={k.kind}
                        defaultChecked={(v.kind ?? "node") === k.kind}
                      />{" "}
                      <span className="txt-medium-weight">
                        {k.kind.charAt(0).toUpperCase() + k.kind.slice(1)}
                      </span>{" "}
                      <span className="txt-small txt-muted">
                        {k.description}, port {k.port}
                      </span>
                    </label>
                  ))}
                </div>
              </fieldset>
              <div className="field">
                <label htmlFor="hostname">Hostname</label>
                <input
                  type="text"
                  id="hostname"
                  name="hostname"
                  required
                  placeholder="shop.example.com"
                  defaultValue={v.hostname}
                />
                <FieldErrors errors={state.errors} name="hostname" />
              </div>
            </div>
          </div>

          <div className="card">
            <div className="card__header">Where it runs</div>
            <div className="card__body">
              <div className="field">
                <label htmlFor="server_ids">Servers</label>
                <select
                  id="server_ids"
                  name="server_ids"
                  multiple
                  size={10}
                  defaultValue={chosen}
                >
                  {form.server_groups.map((g) => (
                    <optgroup key={g.region} label={g.region}>
                      {g.servers.map((s) => (
                        <option key={s.id} value={s.id}>
                          {s.name}
                        </option>
                      ))}
                    </optgroup>
                  ))}
                </select>
                <p className="field__hint">Hold ⌘ or Ctrl to choose several.</p>
              </div>
              <div className="field">
                <label htmlFor="label_selector">
                  …or every server with these labels
                </label>
                <input
                  type="text"
                  id="label_selector"
                  name="label_selector"
                  placeholder="role=web,region=sgp"
                  defaultValue={v.label_selector}
                />
                <FieldErrors errors={state.errors} name="label_selector" />
              </div>
              <div className="field">
                <label htmlFor="destination">Destination</label>
                <input
                  type="text"
                  id="destination"
                  name="destination"
                  placeholder="production"
                  defaultValue={v.destination}
                />
                <p className="field__hint">
                  Optional. Writes a base config plus a destination file.
                </p>
                <FieldErrors errors={state.errors} name="destination" />
              </div>
              <div className="fields fields--row">
                <div className="field">
                  <label htmlFor="app_port">Port</label>
                  <input
                    type="number"
                    id="app_port"
                    name="app_port"
                    placeholder="by kind"
                    defaultValue={v.app_port}
                  />
                  <FieldErrors errors={state.errors} name="app_port" />
                </div>
                <div className="field">
                  <label htmlFor="registry">Registry</label>
                  <input
                    type="text"
                    id="registry"
                    name="registry"
                    defaultValue={v.registry ?? "ghcr.io"}
                  />
                  <FieldErrors errors={state.errors} name="registry" />
                </div>
                <div className="field">
                  <label htmlFor="version">First version</label>
                  <input
                    type="text"
                    id="version"
                    name="version"
                    defaultValue={v.version ?? "latest"}
                  />
                  <FieldErrors errors={state.errors} name="version" />
                </div>
              </div>
              <p className="field__hint">
                The first version is the image tag CI deploys once the pull
                request is merged.
              </p>
            </div>
          </div>
        </div>
        <div className="gap-s flex">
          <Button type="submit" variant="primary" disabled={pending}>
            Open pull request
          </Button>
          <ButtonLink href="/apps" variant="plain">
            Cancel
          </ButtonLink>
        </div>
      </form>
    </>
  )
}

function Proposed({
  proposed,
}: {
  proposed: components["schemas"]["AppProposed"]
}) {
  const p = proposed.proposal
  return (
    <>
      <PageHeader
        title={`${proposed.service} is ${p.direct ? "committed" : "ready for review"}`}
        meta={`It appears on the board once ${p.direct ? "the project syncs" : "the pull request is merged"}.`}
      >
        <a href={p.url} className={buttonClass("primary")}>
          {p.direct ? "View commit" : `Open pull request #${p.number}`}
        </a>
      </PageHeader>
      <div className="grid-2">
        <div className="stack-l">
          <section className="section" aria-labelledby="section-by-hand">
            <div className="section__header">
              <h2 id="section-by-hand" className="section__title">
                Still to do by hand
              </h2>
            </div>
            <ol className="list-numbered">
              {proposed.manual_steps.map((step) => (
                <li key={step}>{step}</li>
              ))}
            </ol>
          </section>
          <section className="section" aria-labelledby="section-files">
            <div className="section__header">
              <h2 id="section-files" className="section__title">
                Files
              </h2>
            </div>
            {proposed.files.map((f) => (
              <CodeBlock key={f.path} code={f.content} label={f.path} />
            ))}
          </section>
        </div>
        <section className="section" aria-labelledby="section-dockerfile">
          <div className="section__header">
            <h2 id="section-dockerfile" className="section__title">
              Dockerfile for {proposed.source_repo}
            </h2>
          </div>
          <CodeBlock code={proposed.instructions} label="Instructions" />
        </section>
      </div>
    </>
  )
}
