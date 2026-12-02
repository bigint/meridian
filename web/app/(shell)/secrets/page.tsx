import type { Metadata } from "next"
import { Disclosure } from "@/components/board"
import {
  PageHeader,
  Section,
  SectionHeader,
  SectionTitle,
  TimeAgo,
} from "@/components/page"
import { pageData } from "@/lib/api/page"
import { api } from "@/lib/api/server"
import { rotateWarning, storedIn } from "@/lib/nodes"
import { ConfirmButton } from "@/components/confirm-button"
import { addSecret, setSecret } from "./actions"
import { Button } from "@/components/ui/button"
import { Field, Filters } from "@/components/ui/field"
import { EmptyRow, Table, TableWrap } from "@/components/ui/table"

export const metadata: Metadata = { title: "Secrets · Meridian" }

export default async function SecretsPage() {
  const { projects } = pageData(
    await (await api()).GET("/api/secrets"),
    "/secrets",
  )
  return (
    <>
      <PageHeader title="Secrets" />
      <p className="text-ink-muted">
        Names come from <code>env.secret</code> and{" "}
        <code>registry.password</code> in your Kaji configs. Values go straight
        to each repository&apos;s encrypted Actions secrets, or, for a project
        that deploys with Meridian&apos;s servers, are kept encrypted in
        Meridian. Meridian never logs or shows them.
      </p>

      {projects.map((project) => (
        <Section key={project.id} aria-labelledby={`project-${project.id}`}>
          <SectionHeader>
            <SectionTitle
              id={`project-${project.id}`}
              count={project.secrets.length}
            >
              {project.name}
            </SectionTitle>
            <span className="font-mono text-xs text-ink-muted">
              {project.repo_full_name}
            </span>
          </SectionHeader>
          <TableWrap>
            <Table>
              <thead>
                <tr>
                  <th scope="col">Name</th>
                  <th scope="col">Used by</th>
                  <th scope="col">Value</th>
                  <th scope="col">Last set</th>
                  <th scope="col">Set or rotate</th>
                </tr>
              </thead>
              <tbody>
                {project.secrets.map((secret) => (
                  <tr key={secret.id}>
                    <th scope="row">
                      <code>{secret.name}</code>
                    </th>
                    <td>
                      {secret.apps.length > 0 ? (
                        secret.apps.join(", ")
                      ) : (
                        <span className="text-ink-faint">
                          not referenced by any config
                        </span>
                      )}
                    </td>
                    <td className="whitespace-nowrap">
                      {storedIn(secret.stored_in, project.deploy_mode)}
                    </td>
                    <td>
                      {secret.last_set_at ? (
                        <TimeAgo time={secret.last_set_at} />
                      ) : (
                        <span className="text-ink-faint">
                          not set through Meridian
                        </span>
                      )}
                    </td>
                    <td>
                      <Filters
                        action={setSecret.bind(null, secret.id, project.id)}
                      >
                        <label
                          htmlFor={`value-${secret.id}`}
                          className="sr-only"
                        >
                          Value for {secret.name}
                        </label>
                        <input
                          type="password"
                          id={`value-${secret.id}`}
                          name="secret_value"
                          required
                          autoComplete="off"
                        />
                        <SetButton
                          warning={rotateWarning(
                            secret.name,
                            project.deploy_mode,
                          )}
                        >
                          {secret.last_set_at ? "Rotate" : "Set"}
                        </SetButton>
                      </Filters>
                    </td>
                  </tr>
                ))}
                {project.secrets.length === 0 && (
                  <EmptyRow columns={5}>No configs reference secrets.</EmptyRow>
                )}
              </tbody>
            </Table>
          </TableWrap>
          <Disclosure summary="Add another name">
            <Filters action={addSecret.bind(null, project.id)}>
              <Field
                label="Name"
                htmlFor={`name-${project.id}`}
                name={`name-${project.id}`}
              >
                <input
                  type="text"
                  id={`name-${project.id}`}
                  name="name"
                  required
                  placeholder="DATABASE_URL"
                  pattern="[A-Za-z_][A-Za-z0-9_]*"
                />
              </Field>
              <Field
                label="Value (optional)"
                htmlFor={`secret_value_${project.id}`}
                name={`secret_value_${project.id}`}
              >
                <input
                  type="password"
                  id={`secret_value_${project.id}`}
                  name="secret_value"
                  autoComplete="off"
                />
              </Field>
              <Button type="submit">Add</Button>
            </Filters>
          </Disclosure>
        </Section>
      ))}
    </>
  )
}

// SetButton asks first when setting the value restarts what reads it.
function SetButton({
  warning,
  children,
}: {
  warning?: string
  children: React.ReactNode
}) {
  if (!warning) return <Button type="submit">{children}</Button>
  return <ConfirmButton message={warning}>{children}</ConfirmButton>
}
