"use client"

import { useActionState, useState } from "react"
import { CodeBlock } from "@/components/code-block"
import { ErrorSummary } from "@/components/form-errors"
import {
  AlertBox,
  PageHeader,
  Section,
  SectionHeader,
  SectionTitle,
} from "@/components/page"
import type { components } from "@/lib/api/schema"
import { proposeApp, type DraftState } from "./actions"
import { Button, ButtonLink, buttonClass } from "@/components/ui/button"
import { Check, Field, Fields, Hint } from "@/components/ui/field"
import { Card, CardHeader, CardBody } from "@/components/ui/card"

type Form = components["schemas"]["NewAppForm"]

const labels: Record<string, string> = {
  project: "Project",
  service: "Service",
  source_repo: "Source repo",
  image: "Image",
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
  const [kind, setKind] = useState<string | undefined>(undefined)
  const [project, setProject] = useState<string | undefined>(undefined)
  if (state.proposed) return <Proposed proposed={state.proposed} />
  const v = state.values ?? {}
  const chosen = (v.server_ids ?? "").split(",").filter(Boolean)
  const projectValue =
    project ?? v.project_id ?? String(projectId ?? form.projects[0]?.id ?? "")
  const nodes =
    form.projects.find((p) => String(p.id) === projectValue)?.deploy_mode ===
    "nodes"
  const isImage = (kind ?? v.kind ?? "node") === "image"
  return (
    <>
      <PageHeader
        title="New app"
        meta="Meridian writes a Kaji config from a template, checks it, and opens a pull request on the infra repository. Nothing runs until it is merged."
      />
      <form action={action} className="flex flex-col gap-5">
        {state.error && (
          <AlertBox tone="bad">
            <p>{state.error}</p>
          </AlertBox>
        )}
        <ErrorSummary errors={state.errors} labels={labels} />
        <div className="grid gap-6 lg:grid-cols-2">
          <Card>
            <CardHeader>The app</CardHeader>
            <CardBody>
              <Field
                label="Infra repository"
                htmlFor="project_id"
                name="project"
                errors={state.errors}
              >
                <select
                  id="project_id"
                  name="project_id"
                  defaultValue={projectValue}
                  onChange={(e) => setProject(e.target.value)}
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
                    The config&apos;s <code>app</code>. Lowercase.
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
                  pattern="[a-z0-9][a-z0-9\-]*"
                  maxLength={40}
                  defaultValue={v.service}
                />
              </Field>
              {isImage ? (
                <Field
                  label="Image"
                  hint="Without a tag: the first version is the tag. A private image needs a registry block added to the config by hand."
                  name="image"
                  errors={state.errors}
                >
                  <input
                    type="text"
                    id="image"
                    name="image"
                    required
                    placeholder="ghcr.io/acme/web"
                    defaultValue={v.image}
                  />
                </Field>
              ) : (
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
              )}
              <Field as="fieldset" label="Kind" name="kind">
                <div className="flex flex-col gap-2">
                  {form.kinds.map((k) => (
                    <Check key={k.kind} align="center">
                      <input
                        type="radio"
                        name="kind"
                        value={k.kind}
                        defaultChecked={(v.kind ?? "node") === k.kind}
                        onChange={() => setKind(k.kind)}
                      />{" "}
                      <span className="font-medium">
                        {k.kind.charAt(0).toUpperCase() + k.kind.slice(1)}
                      </span>{" "}
                      <span className="text-xs text-ink-muted">
                        {k.description}
                        {k.port > 0 && `, port ${k.port}`}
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
            </CardBody>
          </Card>

          <Card>
            <CardHeader>Where it runs</CardHeader>
            <CardBody>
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
                    placeholder={isImage ? "8080" : "by kind"}
                    required={isImage}
                    defaultValue={v.app_port}
                  />
                </Field>
                {!isImage && (
                  <Field label="Registry" name="registry" errors={state.errors}>
                    <input
                      type="text"
                      id="registry"
                      name="registry"
                      defaultValue={v.registry ?? "ghcr.io"}
                    />
                  </Field>
                )}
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
                {isImage
                  ? "The first version is the image tag deployed once the pull request is merged."
                  : nodes
                    ? "The first version is the image tag the servers deploy once the pull request is merged."
                    : "The first version is the image tag CI deploys once the pull request is merged."}
              </Hint>
            </CardBody>
          </Card>
        </div>
        <div className="flex gap-2">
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
      <div className="grid gap-6 lg:grid-cols-2">
        <div className="flex flex-col gap-5">
          <Section aria-labelledby="section-by-hand">
            <SectionHeader>
              <SectionTitle id="section-by-hand">
                Still to do by hand
              </SectionTitle>
            </SectionHeader>
            <ol className="list-decimal space-y-1 ps-5">
              {proposed.manual_steps.map((step) => (
                <li key={step}>{step}</li>
              ))}
            </ol>
          </Section>
          <Section aria-labelledby="section-files">
            <SectionHeader>
              <SectionTitle id="section-files">Files</SectionTitle>
            </SectionHeader>
            {proposed.files.map((f) => (
              <CodeBlock key={f.path} code={f.content} label={f.path} />
            ))}
          </Section>
        </div>
        {proposed.instructions && (
          <Section aria-labelledby="section-dockerfile">
            <SectionHeader>
              <SectionTitle id="section-dockerfile">
                Dockerfile for {proposed.source_repo}
              </SectionTitle>
            </SectionHeader>
            <CodeBlock code={proposed.instructions} label="Instructions" />
          </Section>
        )}
      </div>
    </>
  )
}
