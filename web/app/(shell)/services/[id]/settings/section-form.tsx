"use client";

import { useQuery } from "@tanstack/react-query";
import { AlertBox, Badge } from "@/components/page";
import { SettingsCard } from "@/components/settings/layout";
import { Button } from "@/components/ui/button";
import { Field } from "@/components/ui/field";
import {
  onSubmit,
  type Problems,
  problemsOf,
  useAction
} from "@/lib/api/action";
import { queries } from "@/lib/api/queries";
import type { components } from "@/lib/api/schema";
import { staged } from "@/lib/staged";
import { pluralize } from "@/lib/text";
import { type Section, saveDraft } from "../../changes";

type Service = components["schemas"]["ServiceDetail"];

// The staged names (lib/staged.ts) each section edits.
const sectionNames: Record<Section, string[]> = {
  source: ["repository", "branch", "root directory", "image", "auto-deploy"],
  build: ["Dockerfile path", "build command", "start command"],
  networking: ["port"],
  deploy: ["health check path", "restart policy"]
};

// Two fields side by side where they fit, as the boards lay them out.
export const Pair = ({ children }: { children: React.ReactNode }) => {
  return (
    <div className="grid max-w-160 grid-cols-[repeat(auto-fit,minmax(min(220px,100%),1fr))] gap-4">
      {children}
    </div>
  );
};

// One section of a service's settings, its own form: saving it stages only
// its fields.
export const SectionForm = ({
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
    <SettingsCard id={section} title={title} end={badge ?? meta}>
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
export const Branch = ({ repo, value }: { repo: string; value: string }) => {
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
