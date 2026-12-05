"use client";

import { Icon } from "@/components/icon";
import { SettingsTab } from "@/components/settings/layout";
import { Button } from "@/components/ui/button";
import { Check, Field, Hint } from "@/components/ui/field";
import { useAction } from "@/lib/api/action";
import { resumeAutoDeploy } from "../../../changes";
import { useService, useServiceCrumbs } from "../../frame";
import { Branch, Pair, SectionForm } from "../section-form";
import { Registry } from "./registry";

// A service's settings · Source: where its code or image comes from.
// Saving stages it for the next deploy. An image service's private
// registry credentials apply at once, in a card of their own.
export const ServiceSourceView = () => {
  const service = useService();
  useServiceCrumbs(
    { label: "Settings", href: `/services/${service.id}/settings` },
    { label: "Source" }
  );
  const s = service.draft ?? service.settings;
  const repo = s.source.kind === "repo";
  // A rollback pauses auto-deploy apart from this setting: the box stays
  // ticked, but pushes wait until it is turned back on, which takes effect
  // at once rather than with the next deploy.
  const paused = service.auto_deploy_paused && s.auto_deploy;
  const resume = useAction({
    run: () => resumeAutoDeploy(service.id),
    done: () => ({
      notice: repo
        ? "Auto-deploy is on. The next push deploys."
        : "Auto-deploy is on. The next time the tag moves, it deploys."
    }),
    alert: true
  });
  // What a push is: a commit on the branch, or the image's tag moved to
  // another image.
  const pushes = repo ? (
    <>
      pushes to <span className="font-mono">{s.source.branch}</span>
    </>
  ) : (
    <>
      new images pushed as <span className="font-mono">{s.source.image}</span>
    </>
  );
  const autoDeploy = (
    <>
      <Check>
        <input
          type="checkbox"
          name="auto_deploy"
          value="1"
          defaultChecked={s.auto_deploy}
        />
        <span className="flex flex-col gap-0.5">
          <span>
            {repo ? "Deploy on every push" : "Deploy when the tag moves"}
          </span>
          <span className="text-xs text-ink-muted">
            {paused ? (
              <>
                Paused since a rollback: {pushes} don&apos;t deploy until you
                turn it back on.
              </>
            ) : repo ? (
              <>
                Pushes to <span className="font-mono">{s.source.branch}</span>{" "}
                start a deploy.
              </>
            ) : (
              <>
                Meridian checks the registry each minute, and deploys {pushes}.
                An image by digest never moves.
              </>
            )}
          </span>
        </span>
      </Check>
      {paused && (
        <div>
          <Button
            type="button"
            size="small"
            disabled={resume.isPending}
            onClick={() => resume.mutate()}
          >
            Turn back on
          </Button>
        </div>
      )}
    </>
  );
  return (
    <SettingsTab title="Source">
      <SectionForm
        service={service}
        section="source"
        title="Source"
        meta={repo ? "Where the code comes from" : "The image that runs"}
      >
        {(state) =>
          repo ? (
            <>
              <div className="flex flex-col gap-1">
                <span className="text-xs font-medium text-ink-muted">
                  Repository
                </span>
                <div className="flex max-w-112 items-center gap-2 overflow-x-auto rounded-card border border-line bg-surface px-3 py-2.5 font-mono text-xs whitespace-nowrap">
                  <Icon name="repo" />
                  <span>{s.source.repo}</span>
                </div>
                <Hint>
                  Fixed when the service was made. To deploy another repository,
                  add a new service.
                </Hint>
              </div>
              <Pair>
                <Branch
                  repo={s.source.repo ?? ""}
                  value={s.source.branch ?? ""}
                  errors={state.errors}
                />
                <Field
                  label="Root directory"
                  hint="Where the service's code lives in the repository. Blank is its root."
                  name="root_dir"
                  errors={state.errors}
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
              <Field
                label="Watch paths"
                hint="A push deploys only when it changes a file one of these matches, one a line: * and ? match within a folder, ** across folders; one without a slash matches at any depth, one with one from the repository root; ! before one leaves its files out. No # comments, \ escapes or [ ] classes. Blank watches every file under the root directory."
                name="watch_paths"
                className="max-w-160"
                errors={state.errors}
              >
                <textarea
                  id="watch_paths"
                  name="watch_paths"
                  className="font-mono"
                  rows={3}
                  spellCheck={false}
                  placeholder={"apps/web/**\npackages/shared/**\n!**/*.md"}
                  defaultValue={(s.watch_paths ?? []).join("\n")}
                />
              </Field>
              {autoDeploy}
            </>
          ) : (
            <>
              <Field
                label="Image"
                hint="With a tag or a digest, such as nginx:1.27. Each deploy runs the image the tag names then, by its digest, on every node."
                name="image"
                errors={state.errors}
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
              {autoDeploy}
            </>
          )
        }
      </SectionForm>
      {!repo && <Registry service={service} />}
    </SettingsTab>
  );
};
