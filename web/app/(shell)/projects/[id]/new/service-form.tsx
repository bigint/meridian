"use client"

import { useActionState, useEffect, useState } from "react"
import { ErrorSummary } from "@/components/form-errors"
import { AlertBox } from "@/components/page"
import type { FormState } from "@/lib/api/action"
import type { components } from "@/lib/api/schema"
import { Button } from "@/components/ui/button"
import { Field, Fields } from "@/components/ui/field"
import { branchesOf, createService, launchService } from "../../actions"

type Repo = components["schemas"]["GitHubRepo"]

const initial: FormState = {}

const labels = { name: "Name", source: "Source:" }

// nameFor turns a repository's name into a service name: lower case
// letters, digits and dashes, starting with a letter, at most 31.
function nameFor(repo: string): string {
  return (repo.split("/").pop() ?? "")
    .toLowerCase()
    .replace(/[^a-z0-9-]+/g, "-")
    .replace(/^[^a-z]+/, "")
    .slice(0, 31)
    .replace(/-+$/, "")
}

const choiceOf = (repo: Repo) => `${repo.installation_id}:${repo.full_name}`

function Problems({ state }: { state: FormState }) {
  return (
    <>
      {state.error && (
        <AlertBox tone="bad">
          <p>{state.error}</p>
        </AlertBox>
      )}
      <ErrorSummary errors={state.errors} labels={labels} />
    </>
  )
}

// actionFor is the form's action: add to projectId, or, with none, start a
// new project holding the service.
function actionFor(projectId: number | undefined) {
  return projectId === undefined
    ? launchService
    : createService.bind(null, projectId)
}

function NameField({
  state,
  value,
  onChange,
  launching,
}: {
  state: FormState
  value?: string
  onChange?: (name: string) => void
  launching: boolean
}) {
  return (
    <Field
      label="Name"
      hint={
        launching
          ? "Names the project and its service. Lower case letters, digits and dashes."
          : "Lower case letters, digits and dashes. It names the service's domain."
      }
      name="name"
      errors={state.errors}
    >
      <input
        type="text"
        id="name"
        name="name"
        required
        {...(onChange
          ? { value, onChange: (e) => onChange(e.target.value) }
          : { defaultValue: state.values?.name })}
      />
    </Field>
  )
}

// RepoForm adds a service that Meridian builds from a GitHub repository's
// branch. Picking a repository loads its branches.
export function RepoForm({
  projectId,
  repos,
}: {
  projectId?: number
  repos: Repo[]
}) {
  const [state, action, pending] = useActionState(actionFor(projectId), initial)
  const [choice, setChoice] = useState(
    state.values?.repo ?? choiceOf(repos[0]!),
  )
  const repo = repos.find((r) => choiceOf(r) === choice) ?? repos[0]!
  const [name, setName] = useState(
    state.values?.name ?? nameFor(repo.full_name),
  )
  const [branches, setBranches] = useState<string[] | null>(null)
  const [branch, setBranch] = useState(
    state.values?.branch ?? repo.default_branch,
  )

  useEffect(() => {
    let stale = false
    branchesOf(repo.full_name, repo.installation_id).then((list) => {
      if (!stale) setBranches(list)
    })
    return () => {
      stale = true
    }
  }, [repo.full_name, repo.installation_id])

  // The default branch is always offered, even before GitHub answers.
  const offered = Array.from(
    new Set([repo.default_branch, ...(branches ?? [])]),
  )

  return (
    <form action={action} className="flex flex-col gap-4">
      <input type="hidden" name="kind" value="repo" />
      <Problems state={state} />
      <Fields>
        <Field label="Repository" name="repo">
          <select
            id="repo"
            name="repo"
            value={choice}
            onChange={(e) => {
              const next = repos.find((r) => choiceOf(r) === e.target.value)
              setChoice(e.target.value)
              if (next) {
                setName(nameFor(next.full_name))
                setBranch(next.default_branch)
                setBranches(null)
              }
            }}
          >
            {repos.map((r) => (
              <option key={choiceOf(r)} value={choiceOf(r)}>
                {r.full_name}
              </option>
            ))}
          </select>
        </Field>
        <Field label="Branch" hint="Every push to it deploys." name="branch">
          <select
            id="branch"
            name="branch"
            value={branch}
            onChange={(e) => setBranch(e.target.value)}
          >
            {offered.map((b) => (
              <option key={b} value={b}>
                {b}
              </option>
            ))}
          </select>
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
            defaultValue={state.values?.root_dir}
          />
        </Field>
        <NameField
          state={state}
          value={name}
          onChange={setName}
          launching={projectId === undefined}
        />
      </Fields>
      <div>
        <Button type="submit" variant="primary" disabled={pending}>
          {projectId === undefined ? "Deploy" : "Create service"}
        </Button>
      </div>
    </form>
  )
}

// ImageForm adds a service that runs an image as it is.
export function ImageForm({ projectId }: { projectId?: number }) {
  const [state, action, pending] = useActionState(actionFor(projectId), initial)
  return (
    <form action={action} className="flex flex-col gap-4">
      <input type="hidden" name="kind" value="image" />
      <Problems state={state} />
      <Fields>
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
            placeholder="nginx:1.27"
            defaultValue={state.values?.image}
          />
        </Field>
        <NameField state={state} launching={projectId === undefined} />
      </Fields>
      <div>
        <Button type="submit" variant="primary" disabled={pending}>
          {projectId === undefined ? "Deploy" : "Create service"}
        </Button>
      </div>
    </form>
  )
}
