"use client";

import { useQuery } from "@tanstack/react-query";
import { Badge } from "@/components/page";
import { fieldLabels } from "@/components/service/service-form-parts";
import { CardFoot, SettingsCard } from "@/components/settings/layout";
import { Alert } from "@/components/ui/alert";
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
import { pluralize, toSentence } from "@/lib/text";
import { type Section, saveDraft } from "../../changes";

type Service = components["schemas"]["ServiceDetail"];

// The staged names (lib/staged.ts) each section edits.
const sectionNames: Record<Section, string[]> = {
  source: [
    "source",
    "repository",
    "branch",
    "root directory",
    "image",
    "auto-deploy"
  ],
  build: ["Dockerfile path", "build command", "start command"],
  networking: ["port"],
  deploy: ["health check path", "restart policy", "volume"]
};

// The fields each section shows its errors under. The API checks the
// whole of the settings, so an error can name a field of another section:
// those are listed above the form, by these names.
const sectionFields: Record<Section, string[]> = {
  source: ["branch", "root_dir", "image"],
  build: ["dockerfile_path"],
  networking: ["port"],
  deploy: ["health_path", "max_retries", "volume_path"]
};

// Two fields side by side where they fit, as the boards lay them out.
export const Pair = ({ children }: { children: React.ReactNode }) => {
  return (
    <div className="grid max-w-160 grid-cols-auto-sm gap-4">{children}</div>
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
  const others = Object.entries(state.errors ?? {}).filter(
    ([name]) => !sectionFields[section].includes(name)
  );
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
            <Alert tone="bad">
              <p>{state.error}</p>
            </Alert>
          )}
          {others.length > 0 && (
            <Alert tone="bad" title="Meridian didn't stage this">
              <ul>
                {others.map(([name, messages]) => (
                  <li key={name}>
                    {fieldLabels[name] ?? name} {toSentence(messages)}
                  </li>
                ))}
              </ul>
            </Alert>
          )}
          {children(state)}
        </div>
        <CardFoot
          action={
            <Button
              type="submit"
              variant="primary"
              size="small"
              disabled={save.isPending}
            >
              Save
            </Button>
          }
        />
      </form>
    </SettingsCard>
  );
};

// The branch: picked from the repository's branches when GitHub lists them,
// typed otherwise.
export const Branch = ({
  repo,
  value,
  errors
}: {
  repo: string;
  value: string;
  errors?: Record<string, string[]>;
}) => {
  const branches = useQuery(queries.branches(repo));
  const list = branches.data
    ? [...new Set([value, ...branches.data].filter(Boolean))]
    : null;
  return (
    <Field label="Branch" name="branch" errors={errors}>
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
          maxLength={255}
          defaultValue={value}
        />
      )}
    </Field>
  );
};
