"use client";

import { useQuery } from "@tanstack/react-query";
import { useState } from "react";
import { ErrorSummary } from "@/components/form-errors";
import { AlertBox } from "@/components/page";
import { Button } from "@/components/ui/button";
import { Field, Fields } from "@/components/ui/field";
import {
  field,
  onSubmit,
  type Problems,
  problemsOf,
  useAction
} from "@/lib/api/action";
import { queries } from "@/lib/api/queries";
import type { components } from "@/lib/api/schema";
import { createService, launchService } from "../../changes";

type Repo = components["schemas"]["GitHubRepo"];

const labels = { name: "Name", source: "Source:" };

// nameFor turns a repository's name into a service name: lower case
// letters, digits and dashes, starting with a letter, at most 31.
function nameFor(repo: string): string {
  return (repo.split("/").pop() ?? "")
    .toLowerCase()
    .replace(/[^a-z0-9-]+/g, "-")
    .replace(/^[^a-z]+/, "")
    .slice(0, 31)
    .replace(/-+$/, "");
}

const choiceOf = (repo: Repo) => `${repo.installation_id}:${repo.full_name}`;

// useCreate is the form's change: add to projectId, or, with none, start a
// new project holding the service. Either way the service opens.
function useCreate(projectId: number | undefined) {
  return useAction({
    run: (form: FormData) =>
      projectId === undefined
        ? launchService(form)
        : createService(projectId, form),
    done: (service, form) => ({
      notice:
        field(form, "kind") === "image"
          ? "Service made. Meridian is deploying it."
          : "Service made. Meridian is building it.",
      to: `/services/${service.id}`
    })
  });
}

function ProblemsOf({ problems }: { problems: Problems }) {
  return (
    <>
      {problems.error && (
        <AlertBox tone="bad">
          <p>{problems.error}</p>
        </AlertBox>
      )}
      <ErrorSummary errors={problems.errors} labels={labels} />
    </>
  );
}

function NameField({
  errors,
  value,
  onChange,
  launching
}: {
  errors?: Problems["errors"];
  value?: string;
  onChange?: (name: string) => void;
  launching: boolean;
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
      errors={errors}
    >
      <input
        type="text"
        id="name"
        name="name"
        required
        {...(onChange
          ? { value, onChange: (e) => onChange(e.target.value) }
          : {})}
      />
    </Field>
  );
}

// RepoForm adds a service that Meridian builds from a GitHub repository's
// branch. Picking a repository loads its branches.
export function RepoForm({
  projectId,
  repos
}: {
  projectId?: number;
  repos: [Repo, ...Repo[]];
}) {
  const create = useCreate(projectId);
  const problems = problemsOf(create.error);
  const [choice, setChoice] = useState(choiceOf(repos[0]));
  const repo = repos.find((r) => choiceOf(r) === choice) ?? repos[0];
  const [name, setName] = useState(nameFor(repo.full_name));
  const [branch, setBranch] = useState(repo.default_branch);
  const branches = useQuery(
    queries.branches(repo.full_name, repo.installation_id)
  );

  // The default branch is always offered, even before GitHub answers.
  const offered = Array.from(
    new Set([repo.default_branch, ...(branches.data ?? [])])
  );

  return (
    <form
      onSubmit={onSubmit((fields) => create.mutate(fields))}
      className="flex flex-col gap-4"
    >
      <input type="hidden" name="kind" value="repo" />
      <ProblemsOf problems={problems} />
      <Fields>
        <Field label="Repository" name="repo">
          <select
            id="repo"
            name="repo"
            value={choice}
            onChange={(e) => {
              const next = repos.find((r) => choiceOf(r) === e.target.value);
              setChoice(e.target.value);
              if (next) {
                setName(nameFor(next.full_name));
                setBranch(next.default_branch);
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
          />
        </Field>
        <NameField
          errors={problems.errors}
          value={name}
          onChange={setName}
          launching={projectId === undefined}
        />
      </Fields>
      <div>
        <Button
          type="submit"
          variant="primary"
          disabled={create.isPending || create.isSuccess}
        >
          {projectId === undefined ? "Deploy" : "Create service"}
        </Button>
      </div>
    </form>
  );
}

// ImageForm adds a service that runs an image as it is.
export function ImageForm({ projectId }: { projectId?: number }) {
  const create = useCreate(projectId);
  const problems = problemsOf(create.error);
  return (
    <form
      onSubmit={onSubmit((fields) => create.mutate(fields))}
      className="flex flex-col gap-4"
    >
      <input type="hidden" name="kind" value="image" />
      <ProblemsOf problems={problems} />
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
          />
        </Field>
        <NameField
          errors={problems.errors}
          launching={projectId === undefined}
        />
      </Fields>
      <div>
        <Button
          type="submit"
          variant="primary"
          disabled={create.isPending || create.isSuccess}
        >
          {projectId === undefined ? "Deploy" : "Create service"}
        </Button>
      </div>
    </form>
  );
}
