import type { Metadata } from "next"
import { Disclosure } from "@/components/board"
import { PageHeader, TimeAgo } from "@/components/page"
import { pageData } from "@/lib/api/page"
import { api } from "@/lib/api/server"
import { addSecret, setSecret } from "./actions"
import { Button } from "@/components/ui/button"
import { Field, Filters } from "@/components/ui/field"

export const metadata: Metadata = { title: "Secrets · Meridian" }

export default async function SecretsPage() {
  const { projects } = pageData(
    await (await api()).GET("/api/secrets"),
    "/secrets",
  )
  return (
    <>
      <PageHeader title="Secrets" />
      <p className="txt-muted">
        Names come from <code>env.secret</code> and{" "}
        <code>registry.password</code> in your Kamal configs. Values go straight
        to each repository&apos;s encrypted Actions secrets; Meridian never
        stores, logs or shows them.
      </p>

      {projects.map((project) => (
        <section
          key={project.id}
          className="section"
          aria-labelledby={`project-${project.id}`}
        >
          <div className="section__header">
            <h2 id={`project-${project.id}`} className="section__title">
              {project.name}
              <span className="section__count">{project.secrets.length}</span>
            </h2>
            <span className="mono txt-small txt-muted">
              {project.repo_full_name}
            </span>
          </div>
          <div className="table-wrap">
            <table className="table">
              <thead>
                <tr>
                  <th scope="col">Name</th>
                  <th scope="col">Used by</th>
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
                        <span className="txt-faint">
                          not referenced by any config
                        </span>
                      )}
                    </td>
                    <td>
                      {secret.last_set_at ? (
                        <TimeAgo time={secret.last_set_at} />
                      ) : (
                        <span className="txt-faint">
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
                        <Button type="submit">
                          {secret.last_set_at ? "Rotate" : "Set"}
                        </Button>
                      </Filters>
                    </td>
                  </tr>
                ))}
                {project.secrets.length === 0 && (
                  <tr>
                    <td colSpan={4} className="table__empty">
                      No configs reference secrets.
                    </td>
                  </tr>
                )}
              </tbody>
            </table>
          </div>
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
        </section>
      ))}
    </>
  )
}
