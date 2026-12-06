import { useQuery } from "@tanstack/react-query";
import { useState } from "react";
import { Badge } from "@/components/page";
import { fieldLabels } from "@/components/service/service-form-parts";
import { Alert } from "@/components/ui/alert";
import { Button } from "@/components/ui/button";
import { Card, CardFooter, CardHeader } from "@/components/ui/card";
import { Field } from "@/components/ui/field";
import { UnsavedGuard } from "@/components/unsaved-guard";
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
type Settings = components["schemas"]["ServiceSettings"];

// The staged names (lib/staged.ts) each section edits.
const sectionNames: Record<Section, string[]> = {
  source: [
    "source",
    "repository",
    "branch",
    "root directory",
    "watch paths",
    "image",
    "auto-deploy"
  ],
  build: ["Dockerfile path", "build command", "start command"],
  networking: ["port"],
  deploy: [
    "health check path",
    "health check timeout",
    "restart policy",
    "volume",
    "nodes",
    "memory limit",
    "CPU limit"
  ]
};

// The fields each section shows its errors under. The API checks the
// whole of the settings, so an error can name a field of another section:
// those are listed above the form, by these names.
const sectionFields: Record<Section, string[]> = {
  source: ["branch", "root_dir", "watch_paths", "image"],
  build: ["dockerfile_path"],
  networking: ["port"],
  deploy: [
    "health_path",
    "health_timeout",
    "max_retries",
    "volume_path",
    "memory_mib",
    "cpu_millicores"
  ]
};

// What each section shows of the stored settings (the draft's, else the
// running ones): when it changes, its fields start over from it.
const sectionValues: Record<Section, (s: Settings) => unknown[]> = {
  source: (s) => [
    s.source.kind,
    s.source.branch,
    s.source.root_dir,
    s.watch_paths,
    s.source.image,
    s.auto_deploy
  ],
  build: (s) => [s.source.dockerfile_path, s.build_command, s.start_command],
  networking: (s) => [s.port],
  deploy: (s) => [
    s.health_path,
    s.health_timeout,
    s.restart,
    s.volume_path,
    s.memory_mib,
    s.cpu_millicores
  ]
};

// Whether a form's fields show anything but what they started with.
const edited = (form: HTMLFormElement): boolean => {
  return [...form.elements].some((el) =>
    el instanceof HTMLInputElement
      ? el.type === "checkbox" || el.type === "radio"
        ? el.checked !== el.defaultChecked
        : el.value !== el.defaultValue
      : el instanceof HTMLTextAreaElement
        ? el.value !== el.defaultValue
        : el instanceof HTMLSelectElement &&
          [...el.options].some((o) => o.selected !== o.defaultSelected)
  );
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
  // The fields are seeded from what is stored and keep what is typed over
  // it, so they start over when what is stored changes (a Discard, a save
  // here or in another tab) and after each save here (what was stored is
  // what was sent, trimmed). Edits survive refreshes that change nothing.
  const [saves, setSaves] = useState(0);
  const fresh = JSON.stringify([
    sectionValues[section](service.draft ?? service.settings),
    saves
  ]);
  // Whether the fields hold edits not yet saved.
  const [dirty, setDirty] = useState(false);
  const [dirtyFor, setDirtyFor] = useState(fresh);
  if (dirtyFor !== fresh) {
    setDirtyFor(fresh);
    setDirty(false);
  }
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
    <Card
      as="section"
      id={section}
      aria-labelledby={`h-${section}`}
      className="min-w-0"
    >
      <CardHeader id={`h-${section}`} title={title}>
        {badge ?? (
          <span className="text-xs font-normal text-ink-muted">{meta}</span>
        )}
      </CardHeader>
      <UnsavedGuard
        dirty={dirty}
        message={`Leave without saving the changes to ${title}?`}
      />
      <form
        key={fresh}
        onSubmit={onSubmit((fields) =>
          save.mutate(fields, { onSuccess: () => setSaves((n) => n + 1) })
        )}
        onChange={(event) => setDirty(edited(event.currentTarget))}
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
        <CardFooter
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
    </Card>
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
