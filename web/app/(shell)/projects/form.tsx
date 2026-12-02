"use client"

import { useActionState } from "react"
import { ErrorSummary } from "@/components/form-errors"
import { AlertBox } from "@/components/page"
import type { FormState } from "@/lib/api/action"
import { Button, ButtonLink } from "@/components/ui/button"
import { Check, Field, Fields } from "@/components/ui/field"
import { Card, CardBody } from "@/components/ui/card"
import type { components } from "@/lib/api/schema"
import { DEPLOY_MODES } from "@/lib/nodes"

type DeployMode = components["schemas"]["DeployMode"]

const initial: FormState = {}

// The labels that start a field's error message: "Repo full name must look like owner/name".
const labels: Record<string, string> = {
  name: "Name",
  repo_full_name: "Repo full name",
  default_branch: "Default branch",
  installation_id: "Installation",
  config_globs: "Config globs",
  deploy_mode: "Deploy with",
}

// What the form starts with: a new project's defaults, or the project's own.
export type ProjectFields = {
  name: string
  repo_full_name: string
  default_branch: string
  installation_id: number | null
  config_globs: string[]
  direct_commits: boolean
  deploy_mode: DeployMode
}

const newProject: ProjectFields = {
  name: "",
  repo_full_name: "",
  default_branch: "main",
  installation_id: null,
  config_globs: ["config/*.yml"],
  direct_commits: false,
  deploy_mode: "ci",
}

// ProjectForm adds a project (no id) or edits project id, through action.
export function ProjectForm({
  id,
  project = newProject,
  action: save,
}: {
  id?: number
  project?: ProjectFields
  action: (prev: FormState, form: FormData) => Promise<FormState>
}) {
  const [state, action] = useActionState(save, initial)
  const values = state.values ?? {
    name: project.name,
    repo_full_name: project.repo_full_name,
    default_branch: project.default_branch,
    installation_id: project.installation_id?.toString() ?? "",
    config_globs: project.config_globs.join(", "),
    direct_commits: project.direct_commits ? "1" : "",
    deploy_mode: project.deploy_mode,
  }
  return (
    <form action={action} className="flex flex-col gap-5">
      {state.error && (
        <AlertBox tone="bad">
          <p>{state.error}</p>
        </AlertBox>
      )}
      <ErrorSummary errors={state.errors} labels={labels} />
      <Card>
        <CardBody>
          <Fields>
            <Field label="Name" name="name" errors={state.errors}>
              <input
                type="text"
                name="name"
                id="name"
                required
                autoFocus
                defaultValue={values.name}
              />
            </Field>
            <Field
              label="Repository"
              hint="The GitHub repository that holds your Kaji configs, as owner/name."
              name="repo_full_name"
              errors={state.errors}
            >
              <input
                type="text"
                name="repo_full_name"
                id="repo_full_name"
                required
                placeholder="acme/infra"
                defaultValue={values.repo_full_name}
              />
            </Field>
            <Field label="Branch" name="default_branch" errors={state.errors}>
              <input
                type="text"
                name="default_branch"
                id="default_branch"
                required
                defaultValue={values.default_branch}
              />
            </Field>
            <Field
              label="GitHub App installation ID"
              hint="Shown in the URL after installing the Meridian GitHub App on this repository. Leave blank when Meridian uses a token."
              name="installation_id"
              errors={state.errors}
            >
              <input
                type="number"
                name="installation_id"
                id="installation_id"
                defaultValue={values.installation_id}
              />
            </Field>
            <Field
              label="Config paths"
              hint={
                <>
                  Globs, comma separated. <code>config/shop.staging.yml</code>{" "}
                  is read as the <code>staging</code> destination of{" "}
                  <code>config/shop.yml</code>.
                </>
              }
              name="config_globs"
              errors={state.errors}
            >
              <input
                type="text"
                name="config_globs"
                id="config_globs"
                defaultValue={values.config_globs}
              />
            </Field>
            <Check>
              <input
                type="checkbox"
                name="direct_commits"
                id="direct_commits"
                value="1"
                defaultChecked={values.direct_commits !== ""}
              />{" "}
              <span>
                Commit changes directly instead of opening pull requests
              </span>
            </Check>
            <Field
              as="fieldset"
              label="Deploy with"
              hint="With Meridian's servers, a Kaji node on each server deploys what Git says, and this project's secret values are kept encrypted in Meridian instead of in GitHub."
              name="deploy_mode"
              errors={state.errors}
            >
              <div className="flex flex-col gap-2">
                {DEPLOY_MODES.map(({ mode, label }) => (
                  <Check key={mode} align="center">
                    <input
                      type="radio"
                      name="deploy_mode"
                      value={mode}
                      defaultChecked={values.deploy_mode === mode}
                    />{" "}
                    <span>{label}</span>
                  </Check>
                ))}
              </div>
            </Field>
          </Fields>
        </CardBody>
      </Card>
      <div className="flex gap-2">
        <Button type="submit" variant="primary">
          {id === undefined ? "Create Project" : "Update Project"}
        </Button>
        <ButtonLink
          href={id === undefined ? "/projects" : `/projects/${id}`}
          variant="plain"
        >
          Cancel
        </ButtonLink>
      </div>
    </form>
  )
}
