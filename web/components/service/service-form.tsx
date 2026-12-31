import { useQuery } from "@tanstack/react-query";
import { useState } from "react";
import type { Draft } from "@/components/projects/service-summary";
import { Field, Fields } from "@/components/ui/field";
import {
  field,
  onSubmit,
  type Problems,
  problemsOf,
  useAction
} from "@/lib/api/action";
import { queries } from "@/lib/api/queries";
import type { GitHubRepo } from "@/lib/api/types";
import { createService, launchService } from "@/views/shell/projects/changes";
import {
  Layout,
  NameField,
  nameFor,
  PATH_MAX,
  ProblemsOf,
  Submit
} from "./service-form-parts";
import { RepoList } from "./service-form-repos";

type Repo = GitHubRepo;

const useCreate = (projectId: string | undefined) => {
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

const RepoField = ({
  launching,
  repos,
  repo,
  choice,
  pick,
  usedBy,
  errors
}: {
  launching: boolean;
  repos: [Repo, ...Repo[]];
  repo: Repo;
  choice: string;
  pick: (next: Repo) => void;
  usedBy: Map<string, string[]>;
  errors: Problems["errors"];
}) => {
  const others = (usedBy.get(repo.full_name) ?? []).length;
  return launching ? (
    <Field label="Repository" name="repo" htmlFor="repo-search" errors={errors}>
      <input type="hidden" id="repo" name="repo" value={choice} />
      <RepoList repos={repos} value={choice} onPick={pick} usedBy={usedBy} />
    </Field>
  ) : (
    <Field
      label="Repository"
      name="repo"
      errors={errors}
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
  );
};

const SourceFields = ({
  branch,
  setBranch,
  offered,
  root,
  setRoot,
  errors
}: {
  branch: string;
  setBranch: (branch: string) => void;
  // Null when Meridian couldn't list them.
  offered: string[] | null;
  root: string;
  setRoot: (root: string) => void;
  errors: Problems["errors"];
}) => (
  <Fields layout="columns">
    <Field
      label="Branch"
      hint={
        offered
          ? `Pushes to ${branch} deploy automatically.`
          : `Meridian couldn't list the branches, so type one. Pushes to ${branch} deploy automatically.`
      }
      name="branch"
      errors={errors}
    >
      {offered ? (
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
      ) : (
        <input
          type="text"
          id="branch"
          name="branch"
          required
          maxLength={255}
          value={branch}
          onChange={(e) => setBranch(e.target.value)}
        />
      )}
    </Field>
    <Field
      label="Root directory"
      hint="Where the service's code lives in the repository. Blank is its root."
      name="root_dir"
      errors={errors}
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
      errors={errors}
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
);

export const RepoForm = ({
  projectId,
  repos,
  usedBy,
  summary
}: {
  projectId?: string;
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

  const offered =
    branches.error && !branches.data
      ? null
      : [...new Set([repo.default_branch, ...(branches.data ?? [])])];
  const pick = (next: Repo) => {
    setChoice(next.full_name);
    setName(nameFor(next.full_name));
    setBranch(next.default_branch);
  };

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
        action={<Submit projectId={projectId} create={create} />}
      >
        <ProblemsOf problems={problems} />
        <RepoField
          launching={launching}
          repos={repos}
          repo={repo}
          choice={choice}
          pick={pick}
          usedBy={usedBy}
          errors={problems.errors}
        />
        <SourceFields
          branch={branch}
          setBranch={setBranch}
          offered={offered}
          root={root}
          setRoot={setRoot}
          errors={problems.errors}
        />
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

const DEFAULT_PORT = "8080";

export const ImageForm = ({
  projectId,
  summary
}: {
  projectId?: string;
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
        action={<Submit projectId={projectId} create={create} />}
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
