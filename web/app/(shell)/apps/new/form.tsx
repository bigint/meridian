"use client"

import { useActionState } from "react"
import { CodeBlock } from "@/components/code-block"
import { ErrorSummary } from "@/components/form-errors"
import { AlertBox, PageHeader } from "@/components/page"
import type { components } from "@/lib/api/schema"
import { proposeApp, type DraftState } from "./actions"
import { Button, ButtonLink, buttonClass } from "@/components/ui/button"
import { Check, Field, Fields, Hint } from "@/components/ui/field"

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
              <Field
                label="Infra repository"
                htmlFor="project_id"
                name="project"
                errors={state.errors}
              >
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
              </Field>
              <Field
                label="Name"
                hint={
                  <>
                    Kamal&apos;s <code>service</code>. Lowercase.
                  </>
                }
                name="service"
                errors={state.errors}
              >
                <input
                  type="text"
                  id="service"
                  name="service"
                  required
                  placeholder="shop"
                  pattern="[a-z0-9][a-z0-9_\-]*"
                  defaultValue={v.service}
                />
              </Field>
              <Field
                label="Source repository"
                hint="Where the app's code and Dockerfile live."
                name="source_repo"
                errors={state.errors}
              >
                <input
                  type="text"
                  id="source_repo"
                  name="source_repo"
                  required
                  placeholder="acme/shop"
                  defaultValue={v.source_repo}
                />
              </Field>
              <Field as="fieldset" label="Kind" name="kind">
                <div className="gap-s flex-col">
                  {form.kinds.map((k) => (
                    <Check key={k.kind} className="items-center">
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
                    </Check>
                  ))}
                </div>
              </Field>
              <Field label="Hostname" name="hostname" errors={state.errors}>
                <input
                  type="text"
                  id="hostname"
                  name="hostname"
                  required
                  placeholder="shop.example.com"
                  defaultValue={v.hostname}
                />
              </Field>
            </div>
          </div>

          <div className="card">
            <div className="card__header">Where it runs</div>
            <div className="card__body">
              <Field
                label="Servers"
                hint="Hold ⌘ or Ctrl to choose several."
                name="server_ids"
              >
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
              </Field>
              <Field
                label="…or every server with these labels"
                name="label_selector"
                errors={state.errors}
              >
                <input
                  type="text"
                  id="label_selector"
                  name="label_selector"
                  placeholder="role=web,region=sgp"
                  defaultValue={v.label_selector}
                />
              </Field>
              <Field
                label="Destination"
                hint="Optional. Writes a base config plus a destination file."
                name="destination"
                errors={state.errors}
              >
                <input
                  type="text"
                  id="destination"
                  name="destination"
                  placeholder="production"
                  defaultValue={v.destination}
                />
              </Field>
              <Fields layout="row">
                <Field label="Port" name="app_port" errors={state.errors}>
                  <input
                    type="number"
                    id="app_port"
                    name="app_port"
                    placeholder="by kind"
                    defaultValue={v.app_port}
                  />
                </Field>
                <Field label="Registry" name="registry" errors={state.errors}>
                  <input
                    type="text"
                    id="registry"
                    name="registry"
                    defaultValue={v.registry ?? "ghcr.io"}
                  />
                </Field>
                <Field
                  label="First version"
                  name="version"
                  errors={state.errors}
                >
                  <input
                    type="text"
                    id="version"
                    name="version"
                    defaultValue={v.version ?? "latest"}
                  />
                </Field>
              </Fields>
              <Hint>
                The first version is the image tag CI deploys once the pull
                request is merged.
              </Hint>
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
