"use client";

import { useQuery } from "@tanstack/react-query";
import { useState } from "react";
import { createService, launchService } from "@/app/(shell)/projects/changes";
import type { Draft } from "@/components/projects/service-summary";
import { Field, Fields } from "@/components/ui/field";
import { field, onSubmit, problemsOf, useAction } from "@/lib/api/action";
import { queries } from "@/lib/api/queries";
import type { components } from "@/lib/api/schema";
import {
  Layout,
  NameField,
  nameFor,
  PATH_MAX,
  ProblemsOf,
  Submit
} from "./service-form-parts";
import { RepoList } from "./service-form-repos";

type Repo = components["schemas"]["GitHubRepo"];

// useCreate is the form's change: add to projectId, or, with none, start a
// new project holding the service. Either way the service opens.
const useCreate = (projectId: number | undefined) => {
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
};

// RepoForm adds a service that Meridian builds from a GitHub repository's
// branch. Picking a repository loads its branches. summary draws the aside.
export const RepoForm = ({
  projectId,
  repos,
  usedBy,
  summary
}: {
  projectId?: number;
  repos: [Repo, ...Repo[]];
  usedBy: Map<string, string[]>;
  summary: (draft: Draft) => React.ReactNode;
}) => {
  const create = useCreate(projectId);
  const problems = problemsOf(create.error);
  const launching = projectId === undefined;
  const [choice, setChoice] = useState(repos[0].full_name);
  const repo = repos.find((r) => r.full_name === choice) ?? repos[0];
  const [name, setName] = useState(nameFor(repo.full_name));
  const [branch, setBranch] = useState(repo.default_branch);
  const [root, setRoot] = useState("");
  const branches = useQuery(queries.branches(repo.full_name));

  // The default branch is always offered, even before GitHub answers.
  const offered = Array.from(
    new Set([repo.default_branch, ...(branches.data ?? [])])
  );
  const pick = (next: Repo) => {
    setChoice(next.full_name);
    setName(nameFor(next.full_name));
    setBranch(next.default_branch);
  };
  const others = (usedBy.get(repo.full_name) ?? []).length;

  return (
    <form onSubmit={onSubmit((fields) => create.mutate(fields))}>
      <input type="hidden" name="kind" value="repo" />
      <Layout
        heading={launching ? "Deploy a GitHub repository" : "Repository"}
        icon="repo"
        note={`${repos.length} repositories`}
        aside={summary({
          kind: "repo",
          name,
          repo: repo.full_name,
          branch,
          root
        })}
        footer={
          <>
            Builds <code>{repo.full_name}</code> at the head of {branch}.
          </>
        }
        action={
          <Submit
            pending={create.isPending || create.isSuccess}
            launching={launching}
            cancel={launching ? undefined : `/projects/${projectId}`}
          />
        }
      >
        <ProblemsOf problems={problems} />
        {launching ? (
          <Field
            label="Repository"
            name="repo"
            htmlFor="repo-search"
            errors={problems.errors}
          >
            <input type="hidden" id="repo" name="repo" value={choice} />
            <RepoList
              repos={repos}
              value={choice}
              onPick={pick}
              usedBy={usedBy}
            />
          </Field>
        ) : (
          <Field
            label="Repository"
            name="repo"
            errors={problems.errors}
            hint={`${repo.private ? "Private" : "Public"} · default branch ${repo.default_branch}.${others > 0 ? " Other services here already build from it." : ""}`}
          >
            <select
              id="repo"
              name="repo"
              value={choice}
              onChange={(e) => {
                const next = repos.find((r) => r.full_name === e.target.value);
                if (next) pick(next);
              }}
            >
              {repos.map((r) => (
                <option key={r.full_name} value={r.full_name}>
                  {r.full_name}
                </option>
              ))}
            </select>
          </Field>
        )}
        <Fields layout="columns">
          <Field
            label="Branch"
            hint={`Pushes to ${branch} deploy automatically.`}
            name="branch"
            errors={problems.errors}
          >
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
            hint="Where the service's code lives in the repository. Blank is its root."
            name="root_dir"
            errors={problems.errors}
          >
            <input
              type="text"
              id="root_dir"
              name="root_dir"
              placeholder="apps/web"
              value={root}
              onChange={(e) => setRoot(e.target.value)}
            />
          </Field>
          <Field
            label="Dockerfile path"
            hint="From the root directory. Blank uses its Dockerfile, else Railpack."
            name="dockerfile_path"
            errors={problems.errors}
          >
            <input
              type="text"
              id="dockerfile_path"
              name="dockerfile_path"
              maxLength={PATH_MAX}
              className="font-mono"
              placeholder="apps/web/Dockerfile"
            />
          </Field>
        </Fields>
        <NameField
          errors={problems.errors}
          value={name}
          onChange={setName}
          launching={launching}
        />
      </Layout>
    </form>
  );
};

// The port a service listens on when the form doesn't say.
const DEFAULT_PORT = "8080";

// ImageForm adds a service that runs an image as it is: the image, the
// port it listens on, and, for a private registry, what pulling it takes.
export const ImageForm = ({
  projectId,
  summary
}: {
  projectId?: number;
  summary: (draft: Draft) => React.ReactNode;
}) => {
  const create = useCreate(projectId);
  const problems = problemsOf(create.error);
  const launching = projectId === undefined;
  const [image, setImage] = useState("");
  const [name, setName] = useState("");
  const [port, setPort] = useState(DEFAULT_PORT);
  const [username, setUsername] = useState("");
  return (
    <form onSubmit={onSubmit((fields) => create.mutate(fields))}>
      <input type="hidden" name="kind" value="image" />
      <Layout
        heading={launching ? "Deploy a Docker image" : "Image"}
        icon="image"
        note="Docker Hub, GHCR or any registry the servers can reach"
        aside={summary({ kind: "image", name, image, port, username })}
        footer="No build: the server pulls the image itself."
        action={
          <Submit
            pending={create.isPending || create.isSuccess}
            launching={launching}
            cancel={launching ? undefined : `/projects/${projectId}`}
          />
        }
      >
        <ProblemsOf problems={problems} />
        <Fields layout="columns">
          <Field
            label="Image"
            hint="With a tag or a digest, such as ghcr.io/acme/api:1.4 or nginx:1.27."
            name="image"
            errors={problems.errors}
          >
            <input
              type="text"
              id="image"
              name="image"
              className="font-mono"
              required
              placeholder="ghcr.io/acme/api:1.4"
              value={image}
              onChange={(e) => setImage(e.target.value)}
            />
          </Field>
          <Field
            label="Port"
            hint="The port the image listens on, such as 80 for nginx. Meridian sets PORT to it."
            name="port"
            errors={problems.errors}
          >
            <input
              type="number"
              id="port"
              name="port"
              className="font-mono"
              min={1}
              max={65535}
              required
              value={port}
              onChange={(e) => setPort(e.target.value)}
            />
          </Field>
        </Fields>
        <Fields layout="columns">
          <Field
            label="Registry username"
            hint="Only for a private image. Blank pulls it without signing in."
            name="username"
            errors={problems.errors}
          >
            <input
              type="text"
              id="username"
              name="registry_username"
              autoComplete="off"
              value={username}
              onChange={(e) => setUsername(e.target.value)}
            />
          </Field>
          <Field
            label="Registry password or token"
            hint="Kept sealed, and never shown again. For GHCR, a token that can read packages."
            name="password"
            errors={problems.errors}
          >
            <input
              type="password"
              id="password"
              name="registry_password"
              autoComplete="new-password"
            />
          </Field>
        </Fields>
        <NameField
          errors={problems.errors}
          value={name}
          onChange={setName}
          launching={launching}
          placeholder="api"
        />
      </Layout>
    </form>
  );
};
