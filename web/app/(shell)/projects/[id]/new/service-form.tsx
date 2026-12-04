"use client";

import { useQuery } from "@tanstack/react-query";
import { useState } from "react";
import { ErrorSummary } from "@/components/form-errors";
import { Icon } from "@/components/icon";
import { AlertBox, Badge } from "@/components/page";
import type { Draft } from "@/components/projects/service-summary";
import { Button, ButtonLink } from "@/components/ui/button";
import { CardFooter } from "@/components/ui/card";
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
import { cx } from "@/lib/cx";
import { createService, launchService } from "../../changes";

type Repo = components["schemas"]["GitHubRepo"];

const labels = { name: "Name", repo: "Repository", source: "Source:" };

// nameFor turns a repository's name into a service name: lower case
// letters, digits and dashes, starting with a letter, at most 31.
const nameFor = (repo: string): string => {
  return (repo.split("/").pop() ?? "")
    .toLowerCase()
    .replace(/[^a-z0-9-]+/g, "-")
    .replace(/^[^a-z]+/, "")
    .slice(0, 31)
    .replace(/-+$/, "");
};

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

const ProblemsOf = ({ problems }: { problems: Problems }) => {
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
};

// The form's card, and the aside beside it.
const Layout = ({
  heading,
  note,
  icon,
  footer,
  aside,
  children
}: {
  heading: string;
  note?: React.ReactNode;
  icon: "repo" | "image";
  footer: React.ReactNode;
  aside: React.ReactNode;
  children: React.ReactNode;
}) => {
  return (
    <div className="flex flex-wrap items-start gap-6">
      <section className="min-w-0 flex-[2_1_520px] rounded-tile border border-line bg-canvas">
        <div className="flex flex-wrap items-center justify-between gap-2 border-b border-line px-4 py-2.5 font-medium">
          <span className="inline-flex items-center gap-2">
            <Icon name={icon} />
            {heading}
          </span>
          {note && (
            <span className="text-xs font-normal text-ink-muted">{note}</span>
          )}
        </div>
        <div className="flex flex-col gap-5 p-4">{children}</div>
        <CardFooter>{footer}</CardFooter>
      </section>
      {aside}
    </div>
  );
};

const Submit = ({
  pending,
  launching,
  cancel
}: {
  pending: boolean;
  launching: boolean;
  cancel?: string;
}) => {
  return (
    <span className="ms-auto inline-flex gap-2">
      {cancel && (
        <ButtonLink href={cancel} variant="plain">
          Cancel
        </ButtonLink>
      )}
      <Button type="submit" variant="primary" disabled={pending}>
        <Icon name={launching ? "deploying" : "plus"} />
        {launching ? "Deploy" : "Create service"}
      </Button>
    </span>
  );
};

const Foot = ({
  children,
  action
}: {
  children: React.ReactNode;
  action: React.ReactNode;
}) => {
  return (
    <div className="flex flex-wrap items-center gap-3">
      <span>{children}</span>
      {action}
    </div>
  );
};

const NameField = ({
  errors,
  value,
  onChange,
  launching,
  placeholder
}: {
  errors?: Problems["errors"];
  value: string;
  onChange: (name: string) => void;
  launching: boolean;
  placeholder?: string;
}) => {
  return (
    <Field
      label={launching ? "Name" : "Service name"}
      hint={
        launching
          ? "Names the project and its first service. Lower case letters, digits and dashes."
          : "Lower case letters, digits and dashes."
      }
      name="name"
      errors={errors}
    >
      <input
        type="text"
        id="name"
        name="name"
        required
        placeholder={placeholder}
        value={value}
        onChange={(e) => onChange(e.target.value)}
      />
    </Field>
  );
};

// The repositories to pick from, with a search box and a mark on the ones
// a project already builds.
const RepoList = ({
  repos,
  value,
  onPick,
  usedBy
}: {
  repos: Repo[];
  value: string;
  onPick: (repo: Repo) => void;
  usedBy: Map<string, string[]>;
}) => {
  const [q, setQ] = useState("");
  const needle = q.trim().toLowerCase();
  const shown = repos.filter((r) => r.full_name.toLowerCase().includes(needle));
  return (
    <div className="overflow-hidden rounded-lg border border-line">
      <div className="relative border-b border-line">
        <Icon
          name="search"
          className="pointer-events-none absolute start-2.5 top-2.5 size-4 text-ink-faint"
        />
        <input
          type="search"
          id="repo-search"
          aria-label="Search repositories"
          placeholder={`Search ${repos.length} repositories`}
          value={q}
          onChange={(e) => setQ(e.target.value)}
          className="w-full rounded-none border-0 ps-8"
        />
      </div>
      <ul aria-label="Repositories" className="max-h-80 overflow-y-auto">
        {shown.length === 0 && (
          <li className="px-4 py-3 text-sm text-ink-muted">
            No repository matches.
          </li>
        )}
        {shown.map((r) => {
          const on = r.full_name === value;
          const used = usedBy.get(r.full_name) ?? [];
          return (
            <li key={r.full_name}>
              <button
                type="button"
                aria-pressed={on}
                onClick={() => onPick(r)}
                className={cx(
                  "flex w-full cursor-pointer items-center gap-3 border-b border-line px-4 py-2.5 text-start last:border-b-0 hover:bg-surface",
                  on && "bg-accent-soft"
                )}
              >
                <Icon name="repo" className="text-ink-faint" />
                <span className="flex min-w-0 flex-1 flex-col gap-0.5">
                  <span className="flex flex-wrap items-center gap-2">
                    <span className="font-mono text-sm">{r.full_name}</span>
                    {r.private && <Badge>Private</Badge>}
                    {used.length > 0 && <Badge>in {used.join(", ")}</Badge>}
                  </span>
                  <span className="text-xs text-ink-muted">
                    default branch <code>{r.default_branch}</code>
                  </span>
                </span>
                {on && <Icon name="copied" className="text-accent" />}
              </button>
            </li>
          );
        })}
      </ul>
    </div>
  );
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
          <Foot
            action={
              <Submit
                pending={create.isPending || create.isSuccess}
                launching={launching}
                cancel={launching ? undefined : `/projects/${projectId}`}
              />
            }
          >
            Builds <code>{repo.full_name}</code> at the head of {branch}.
          </Foot>
        }
      >
        <ProblemsOf problems={problems} />
        {launching ? (
          <Field label="Repository" name="repo" htmlFor="repo-search">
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
            hint="Where the app lives in the repository. Blank is its root."
            name="root_dir"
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
          >
            <input
              type="text"
              id="dockerfile_path"
              name="dockerfile_path"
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

// ImageForm adds a service that runs an image as it is.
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
  return (
    <form onSubmit={onSubmit((fields) => create.mutate(fields))}>
      <input type="hidden" name="kind" value="image" />
      <Layout
        heading={launching ? "Deploy a Docker image" : "Image"}
        icon="image"
        note="Docker Hub, GHCR or any registry the servers can reach"
        aside={summary({ kind: "image", name, image })}
        footer={
          <Foot
            action={
              <Submit
                pending={create.isPending || create.isSuccess}
                launching={launching}
                cancel={launching ? undefined : `/projects/${projectId}`}
              />
            }
          >
            No build: the server pulls the image itself.
          </Foot>
        }
      >
        <ProblemsOf problems={problems} />
        <Field
          label="Image"
          hint="With a tag or a digest, such as nginx:1.27 or ghcr.io/acme/tool:2.1."
          name="image"
        >
          <input
            type="text"
            id="image"
            name="image"
            required
            placeholder="nginx:1.27"
            value={image}
            onChange={(e) => setImage(e.target.value)}
          />
        </Field>
        <NameField
          errors={problems.errors}
          value={name}
          onChange={setName}
          launching={launching}
          placeholder="nginx"
        />
      </Layout>
    </form>
  );
};
