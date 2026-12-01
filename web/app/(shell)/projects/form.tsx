"use client"

import Link from "next/link"
import { useActionState } from "react"
import { ErrorSummary, FieldErrors } from "@/components/form-errors"
import { AlertBox } from "@/components/page"
import type { FormState } from "@/lib/api/action"

const initial: FormState = {}

// The labels that start a field's error message, as Rails' human attribute
// names: "Repo full name must look like owner/name".
const labels: Record<string, string> = {
  name: "Name",
  repo_full_name: "Repo full name",
  default_branch: "Default branch",
  installation_id: "Installation",
  config_globs: "Config globs",
}

// What the form starts with: a new project's defaults, or the project's own.
export type ProjectFields = {
  name: string
  repo_full_name: string
  default_branch: string
  installation_id: number | null
  config_globs: string[]
  direct_commits: boolean
}

const newProject: ProjectFields = {
  name: "",
  repo_full_name: "",
  default_branch: "main",
  installation_id: null,
  config_globs: ["config/deploy*.yml"],
  direct_commits: false,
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
  }
  return (
    <form action={action} className="stack-l">
      {state.error && (
        <AlertBox tone="bad">
          <p>{state.error}</p>
        </AlertBox>
      )}
      <ErrorSummary errors={state.errors} labels={labels} />
      <div className="card">
        <div className="card__body">
          <div className="fields">
            <div className="field">
              <label htmlFor="name">Name</label>
              <input
                type="text"
                name="name"
                id="name"
                required
                autoFocus
                defaultValue={values.name}
              />
              <FieldErrors errors={state.errors} name="name" />
            </div>
            <div className="field">
              <label htmlFor="repo_full_name">Repository</label>
              <input
                type="text"
                name="repo_full_name"
                id="repo_full_name"
                required
                placeholder="acme/infra"
                defaultValue={values.repo_full_name}
              />
              <p className="field__hint">
                The GitHub repository that holds your Kamal configs, as
                owner/name.
              </p>
              <FieldErrors errors={state.errors} name="repo_full_name" />
            </div>
            <div className="field">
              <label htmlFor="default_branch">Branch</label>
              <input
                type="text"
                name="default_branch"
                id="default_branch"
                required
                defaultValue={values.default_branch}
              />
              <FieldErrors errors={state.errors} name="default_branch" />
            </div>
            <div className="field">
              <label htmlFor="installation_id">
                GitHub App installation ID
              </label>
              <input
                type="number"
                name="installation_id"
                id="installation_id"
                defaultValue={values.installation_id}
              />
              <p className="field__hint">
                Shown in the URL after installing the Meridian GitHub App on
                this repository. Leave blank when Meridian uses a token.
              </p>
              <FieldErrors errors={state.errors} name="installation_id" />
            </div>
            <div className="field">
              <label htmlFor="config_globs">Config paths</label>
              <input
                type="text"
                name="config_globs"
                id="config_globs"
                defaultValue={values.config_globs}
              />
              <p className="field__hint">
                Globs, comma separated. <code>config/deploy.staging.yml</code>{" "}
                is read as the <code>staging</code> destination of{" "}
                <code>config/deploy.yml</code>.
              </p>
              <FieldErrors errors={state.errors} name="config_globs" />
            </div>
            <label className="check">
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
            </label>
          </div>
        </div>
      </div>
      <div className="flex gap-s">
        <button type="submit" className="btn btn--primary">
          {id === undefined ? "Create Project" : "Update Project"}
        </button>
        <Link
          href={id === undefined ? "/projects" : `/projects/${id}`}
          className="btn btn--plain"
        >
          Cancel
        </Link>
      </div>
    </form>
  )
}
