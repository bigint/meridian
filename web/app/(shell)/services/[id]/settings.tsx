"use client";

import { useQuery } from "@tanstack/react-query";
import { useEffect, useState } from "react";
import { ConfirmButton } from "@/components/confirm-button";
import { Icon } from "@/components/icon";
import { AlertBox, Badge } from "@/components/page";
import { Button } from "@/components/ui/button";
import { Check, Field, Hint } from "@/components/ui/field";
import {
  onSubmit,
  type Problems,
  problemsOf,
  useAction
} from "@/lib/api/action";
import { queries } from "@/lib/api/queries";
import type { components } from "@/lib/api/schema";
import { staged } from "@/lib/staged";
import { pluralize, toSentence } from "@/lib/text";
import { deleteService, type Section, saveDraft } from "../changes";
import { Domains, SettingsCard } from "./domains";

type Service = components["schemas"]["ServiceDetail"];
type Settings = components["schemas"]["ServiceSettings"];

// The staged names (lib/staged.ts) each section edits.
const sectionNames: Record<Section, string[]> = {
  source: ["repository", "branch", "root directory", "image", "auto-deploy"],
  build: ["build command", "start command"],
  networking: ["port"],
  deploy: ["health check path", "restart policy"]
};

const nav = [
  ["source", "Source"],
  ["build", "Build"],
  ["networking", "Networking"],
  ["domains", "Domains"],
  ["deploy", "Deploy"],
  ["danger", "Danger"]
] as const;

// Two fields side by side where they fit, as the boards lay them out.
const Pair = ({ children }: { children: React.ReactNode }) => {
  return (
    <div className="grid max-w-160 grid-cols-[repeat(auto-fit,minmax(min(220px,100%),1fr))] gap-4">
      {children}
    </div>
  );
};

// One section of the Settings tab, its own form: saving it stages only its
// fields.
const SectionForm = ({
  service,
  section,
  title,
  meta,
  children
}: {
  service: Service;
  section: Section;
  title: string;
  meta: string;
  children: (state: Problems) => React.ReactNode;
}) => {
  const save = useAction({
    run: (form: FormData) => saveDraft(service.id, form),
    done: () => ({ notice: "Staged. Deploy the changes to apply them." })
  });
  const state = problemsOf(save.error);
  const names = staged(service.settings, service.draft).filter((n) =>
    sectionNames[section].includes(n)
  );
  const badge =
    names.length > 0 ? (
      <Badge tone="info">
        {names.length === 1
          ? `${names[0]?.replace(/^./, (c) => c.toUpperCase())} staged`
          : `${pluralize(names.length, "change")} staged`}
      </Badge>
    ) : undefined;
  return (
    <SettingsCard id={section} title={title} meta={badge ?? meta}>
      <form
        onSubmit={onSubmit((fields) => save.mutate(fields))}
        className="flex flex-col"
      >
        <div className="flex flex-col gap-4 p-4">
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
        </div>
        <div className="flex justify-end border-t border-line px-4 py-2.5">
          <Button type="submit" size="small" disabled={save.isPending}>
            Save {title.toLowerCase()}
          </Button>
        </div>
      </form>
    </SettingsCard>
  );
};

// The branch: picked from the repository's branches when GitHub lists them,
// typed otherwise.
const Branch = ({ repo, value }: { repo: string; value: string }) => {
  const branches = useQuery(queries.branches(repo));
  const list = branches.data
    ? [...new Set([value, ...branches.data].filter(Boolean))]
    : null;
  return (
    <Field label="Branch" name="branch">
      {list ? (
        <select id="branch" name="branch" defaultValue={value}>
          {list.map((b) => (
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
          defaultValue={value}
        />
      )}
    </Field>
  );
};

// The Settings tab, in Railway's order: Source, Build, Networking, Domains,
// Deploy, Danger. It shows the staged settings when there are some; saving
// a section stages it, and the banner deploys what is staged.
export const ServiceSettings = ({
  service,
  deployments
}: {
  service: Service;
  deployments: number;
}) => {
  const s: Settings = service.draft ?? service.settings;
  const repo = s.source.kind === "repo";
  // The section the address points at: a deep link to #domains marks
  // Domains, and so does a click or the browser's back button.
  const [current, setCurrent] = useState<string>("source");
  useEffect(() => {
    const follow = () => {
      const id = window.location.hash.slice(1);
      if (nav.some(([key]) => key === id)) setCurrent(id);
    };
    follow();
    window.addEventListener("hashchange", follow);
    return () => window.removeEventListener("hashchange", follow);
  }, []);
  const remove = useAction({
    run: () => deleteService(service.id),
    done: () => ({
      notice: "Service deleted. Meridian removes it from its node.",
      to: `/projects/${service.project.id}`
    }),
    alert: true
  });
  const gone = [
    pluralize(service.variables_count, "variable"),
    // The list holds the newest 50 at most, so past that it can't count.
    deployments < 50 ? pluralize(deployments, "deployment") : "its deployments"
  ];
  return (
    <div className="flex flex-wrap items-start gap-8">
      <nav
        aria-label="Settings sections"
        className="sticky top-20 max-w-50 flex-[1_1_168px]"
      >
        <div className="flex flex-col gap-0.5">
          {nav.map(([id, label]) => (
            <a
              key={id}
              href={`#${id}`}
              onClick={() => setCurrent(id)}
              aria-current={current === id ? "location" : undefined}
              className="flex items-center rounded-lg px-2.5 py-1.75 text-ink-muted hover:bg-raised hover:text-ink aria-[current=location]:bg-accent-soft aria-[current=location]:font-medium aria-[current=location]:text-accent-strong"
            >
              {label}
            </a>
          ))}
        </div>
        <p className="px-2.5 pt-3 text-xs text-ink-muted">
          Changes to Source, Build, Networking and Deploy are staged until the
          next deploy. Domains apply at once.
        </p>
      </nav>

      <div className="flex min-w-0 flex-[999_1_560px] flex-col gap-4">
        <SectionForm
          service={service}
          section="source"
          title="Source"
          meta="Where the code comes from"
        >
          {() =>
            repo ? (
              <>
                <div className="flex flex-col gap-1">
                  <span className="text-xs font-medium text-ink-muted">
                    Repository
                  </span>
                  <div className="flex max-w-112 items-center gap-2 overflow-x-auto rounded-lg border border-line bg-surface px-3 py-2.5 font-mono text-xs whitespace-nowrap">
                    <Icon name="repo" />
                    <span>{s.source.repo}</span>
                  </div>
                  <Hint>
                    Fixed when the service was made. To deploy another
                    repository, add a new service.
                  </Hint>
                </div>
                <Pair>
                  <Branch
                    repo={s.source.repo ?? ""}
                    value={s.source.branch ?? ""}
                  />
                  <Field
                    label="Root directory"
                    hint="Where the app lives in the repository. Blank is its root."
                    name="root_dir"
                  >
                    <input
                      type="text"
                      id="root_dir"
                      name="root_dir"
                      className="font-mono"
                      placeholder="apps/web"
                      defaultValue={s.source.root_dir}
                    />
                  </Field>
                </Pair>
                <Check>
                  <input
                    type="checkbox"
                    name="auto_deploy"
                    value="1"
                    defaultChecked={s.auto_deploy}
                  />
                  <span className="flex flex-col gap-0.5">
                    <span>Deploy on every push</span>
                    <span className="text-xs text-ink-muted">
                      Pushes to{" "}
                      <span className="font-mono">{s.source.branch}</span> start
                      a deploy.
                    </span>
                  </span>
                </Check>
              </>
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
                  className="font-mono"
                  required
                  defaultValue={s.source.image}
                />
              </Field>
            )
          }
        </SectionForm>

        <SectionForm
          service={service}
          section="build"
          title="Build"
          meta="How the image is made and started"
        >
          {() => (
            <>
              {repo && (
                <>
                  <Hint>
                    Meridian builds with the Dockerfile in the root directory,
                    or with Railpack when there is none.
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
                      defaultValue={s.build_command}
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
                  defaultValue={s.start_command}
                />
              </Field>
            </>
          )}
        </SectionForm>

        <SectionForm
          service={service}
          section="networking"
          title="Networking"
          meta="Where Torii sends its requests"
        >
          {(state) => (
            <Pair>
              <Field
                label="Port"
                hint="Meridian sets PORT to it and sends the domains' requests there."
                name="port"
                errors={state.errors}
              >
                <input
                  type="number"
                  id="port"
                  name="port"
                  className="font-mono"
                  min={1}
                  max={65535}
                  required
                  defaultValue={s.port}
                />
              </Field>
            </Pair>
          )}
        </SectionForm>

        <Domains service={service} />

        <SectionForm
          service={service}
          section="deploy"
          title="Deploy"
          meta="When a new container counts as healthy"
        >
          {(state) => (
            <>
              <Field
                label="Health check path"
                hint="A new deploy takes traffic once this answers. Blank waits for the port to open."
                name="health_path"
                className="max-w-160"
              >
                <input
                  type="text"
                  id="health_path"
                  name="health_path"
                  className="font-mono"
                  placeholder="/up"
                  defaultValue={s.health_path}
                />
              </Field>
              <Pair>
                <Field label="Restart policy" name="restart_policy">
                  <select
                    id="restart_policy"
                    name="restart_policy"
                    defaultValue={s.restart.policy}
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
                    className="font-mono"
                    min={0}
                    required
                    defaultValue={s.restart.max_retries}
                  />
                </Field>
              </Pair>
            </>
          )}
        </SectionForm>

        <SettingsCard id="danger" title="Danger" danger>
          <div className="flex flex-wrap items-center gap-4 p-4">
            <div className="flex min-w-0 flex-[1_1_320px] flex-col gap-0.5">
              <span className="font-medium">Delete {service.name}</span>
              <span className="text-xs text-ink-muted">
                Stops its containers
                {service.server ? ` on ${service.server.name}` : ""}
                {service.domains.length > 0 &&
                  `, stops serving ${toSentence(service.domains)}`}
                , and deletes {toSentence(gone)}. This can&apos;t be undone.
              </span>
            </div>
            <ConfirmButton
              message={`Delete ${service.name}? Meridian removes it from its node, and its deployments and variables are gone.`}
              variant="danger"
              disabled={remove.isPending || remove.isSuccess}
              onConfirm={() => remove.mutate()}
            >
              Delete service
            </ConfirmButton>
          </div>
        </SettingsCard>
      </div>
    </div>
  );
};
