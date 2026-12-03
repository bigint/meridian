"use client"

import { useActionState } from "react"
import { ConfirmButton } from "@/components/confirm-button"
import { AlertBox } from "@/components/page"
import type { FormState } from "@/lib/api/action"
import type { components } from "@/lib/api/schema"
import { parameterize } from "@/lib/text"
import { Button } from "@/components/ui/button"
import { Card, CardBody, CardHeader } from "@/components/ui/card"
import { Facts } from "@/components/ui/facts"
import { Check, Field, Fields, Hint } from "@/components/ui/field"
import { deleteService, saveDraft } from "../actions"

type Service = components["schemas"]["ServiceDetail"]
type Settings = components["schemas"]["ServiceSettings"]

const initial: FormState = {}

// One section of the Settings tab, its own form: saving it stages only its
// fields.
function SectionForm({
  serviceId,
  section,
  title,
  children,
}: {
  serviceId: number
  section: "source" | "build" | "networking" | "deploy"
  title: string
  children: (state: FormState) => React.ReactNode
}) {
  const [state, action, pending] = useActionState(
    saveDraft.bind(null, serviceId),
    initial,
  )
  const id = `settings-${parameterize(title)}`
  return (
    <Card as="section" aria-labelledby={id}>
      <CardHeader>
        <h2 id={id} className="text-sm font-semibold">
          {title}
        </h2>
      </CardHeader>
      <CardBody>
        <form action={action} className="flex flex-col gap-4">
          <input type="hidden" name="section" value={section} />
          {state.error && (
            <AlertBox tone="bad">
              <p>{state.error}</p>
            </AlertBox>
          )}
          {state.errors?.settings && (
            <AlertBox tone="bad" title="Meridian didn't stage this">
              <ul>
                {state.errors.settings.map((message) => (
                  <li key={message}>{message}</li>
                ))}
              </ul>
            </AlertBox>
          )}
          {children(state)}
          <div>
            <Button type="submit" disabled={pending}>
              Save {title.toLowerCase()}
            </Button>
          </div>
        </form>
      </CardBody>
    </Card>
  )
}

// The Settings tab, in Railway's order: Source, Build, Networking, Deploy,
// Danger. It shows the staged settings when there are some; saving a section
// stages it, and the banner deploys what is staged.
export function ServiceSettings({ service }: { service: Service }) {
  const s: Settings = service.draft ?? service.settings
  const repo = s.source.kind === "repo"
  return (
    <div className="flex max-w-3xl flex-col gap-5">
      <SectionForm serviceId={service.id} section="source" title="Source">
        {(state) =>
          repo ? (
            <Fields>
              <Facts>
                <dt>Repository</dt>
                <dd className="font-mono text-xs">{s.source.repo}</dd>
              </Facts>
              <Field label="Branch" name="branch">
                <input
                  type="text"
                  id="branch"
                  name="branch"
                  required
                  defaultValue={state.values?.branch ?? s.source.branch}
                />
              </Field>
              <Field
                label="Root directory"
                hint="Where the app lives in the repository. Blank is its root."
                name="root_dir"
              >
                <input
                  type="text"
                  id="root_dir"
                  name="root_dir"
                  placeholder="apps/web"
                  defaultValue={state.values?.root_dir ?? s.source.root_dir}
                />
              </Field>
              <Check align="center">
                <input
                  type="checkbox"
                  name="auto_deploy"
                  value="1"
                  defaultChecked={s.auto_deploy}
                />{" "}
                <span>Deploy on every push to the branch</span>
              </Check>
            </Fields>
          ) : (
            <Field
              label="Image"
              hint="With a tag or a digest, such as nginx:1.27."
              name="image"
            >
              <input
                type="text"
                id="image"
                name="image"
                required
                defaultValue={state.values?.image ?? s.source.image}
              />
            </Field>
          )
        }
      </SectionForm>

      <SectionForm serviceId={service.id} section="build" title="Build">
        {(state) => (
          <Fields>
            {repo && (
              <>
                <Hint>
                  Meridian builds with the Dockerfile in the root directory, or
                  with Railpack when there is none.
                </Hint>
                <Field
                  label="Build command"
                  hint="Blank lets Railpack pick one. A Dockerfile ignores it."
                  name="build_command"
                >
                  <input
                    type="text"
                    id="build_command"
                    name="build_command"
                    className="font-mono"
                    defaultValue={
                      state.values?.build_command ?? s.build_command
                    }
                  />
                </Field>
              </>
            )}
            <Field
              label="Start command"
              hint="Blank runs the image's own command."
              name="start_command"
            >
              <input
                type="text"
                id="start_command"
                name="start_command"
                className="font-mono"
                defaultValue={state.values?.start_command ?? s.start_command}
              />
            </Field>
          </Fields>
        )}
      </SectionForm>

      <SectionForm
        serviceId={service.id}
        section="networking"
        title="Networking"
      >
        {(state) => (
          <Fields>
            <Facts>
              <dt>Domain</dt>
              <dd>
                {service.domain ? (
                  <a
                    href={`https://${service.domain}`}
                    className="font-mono text-xs"
                  >
                    {service.domain}
                  </a>
                ) : (
                  <span className="text-ink-faint">
                    Generated at the first deploy
                  </span>
                )}
              </dd>
            </Facts>
            <Field
              label="Port"
              hint="Meridian sets PORT to it and sends the domain's requests there."
              name="port"
              errors={state.errors}
            >
              <input
                type="number"
                id="port"
                name="port"
                min={1}
                max={65535}
                required
                defaultValue={state.values?.port ?? s.port}
              />
            </Field>
          </Fields>
        )}
      </SectionForm>

      <SectionForm serviceId={service.id} section="deploy" title="Deploy">
        {(state) => (
          <Fields>
            <Field
              label="Health check path"
              hint="A new deploy takes traffic once this answers. Blank waits for the port to open."
              name="health_path"
            >
              <input
                type="text"
                id="health_path"
                name="health_path"
                placeholder="/up"
                defaultValue={state.values?.health_path ?? s.health_path}
              />
            </Field>
            <Field label="Restart policy" name="restart_policy">
              <select
                id="restart_policy"
                name="restart_policy"
                defaultValue={state.values?.restart_policy ?? s.restart.policy}
              >
                <option value="on-failure">On failure</option>
                <option value="always">Always</option>
                <option value="no">Never</option>
              </select>
            </Field>
            <Field
              label="Max retries"
              hint="For On failure: how often Docker restarts it before giving up."
              name="max_retries"
              errors={state.errors}
            >
              <input
                type="number"
                id="max_retries"
                name="max_retries"
                min={0}
                required
                defaultValue={
                  state.values?.max_retries ?? s.restart.max_retries
                }
              />
            </Field>
          </Fields>
        )}
      </SectionForm>

      <Card as="section" aria-labelledby="settings-danger">
        <CardHeader>
          <h2 id="settings-danger" className="text-sm font-semibold">
            Danger
          </h2>
        </CardHeader>
        <CardBody>
          <form
            action={deleteService.bind(null, service.id, service.project.id)}
          >
            <ConfirmButton
              message={`Delete ${service.name}? Meridian removes it from its node, and its deployments and variables are gone.`}
              variant="danger"
            >
              Delete service
            </ConfirmButton>
          </form>
        </CardBody>
      </Card>
    </div>
  )
}
