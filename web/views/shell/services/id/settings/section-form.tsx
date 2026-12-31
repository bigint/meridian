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
import type { ServiceDetail, ServiceSettings } from "@/lib/api/types";
import { useCan } from "@/lib/role";
import { staged } from "@/lib/staged";
import { pluralize, toSentence } from "@/lib/text";
import { type Section, saveDraft } from "../../changes";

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
    "memory limit",
    "CPU limit"
  ]
};

// The API checks all settings, so errors for other sections' fields are listed above the form.
const sectionFields: Record<Section, string[]> = {
  source: ["branch", "root_dir", "watch_paths", "image"],
  build: ["dockerfile_path"],
  networking: ["port"],
  deploy: [
    "health_path",
    "health_timeout",
    "max_retries",
    "memory_mib",
    "cpu_millicores"
  ]
};

const sectionValues: Record<Section, (s: ServiceSettings) => unknown[]> = {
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
    s.memory_mib,
    s.cpu_millicores
  ]
};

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

export const Pair = ({ children }: { children: React.ReactNode }) => {
  return (
    <div className="grid max-w-160 grid-cols-auto-sm gap-4">{children}</div>
  );
};

export const SectionForm = ({
  service,
  section,
  title,
  meta,
  children
}: {
  service: ServiceDetail;
  section: Section;
  title: string;
  meta: string;
  children: (state: Problems) => React.ReactNode;
}) => {
  const writes = useCan("member");
  const save = useAction({
    run: (form: FormData) => saveDraft(service.id, form),
    done: () => {
      setDirty(false);
      return { notice: "Staged. Deploy the changes to apply them." };
    }
  });
  const state = problemsOf(save.error);
  // Fields restart when what is stored changes (a Discard, a save here or elsewhere); edits survive no-op refreshes.
  const [saves, setSaves] = useState(0);
  const fresh = JSON.stringify([
    sectionValues[section](service.draft ?? service.settings),
    saves
  ]);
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
        <fieldset disabled={!writes} className="contents">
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
              writes ? (
                <Button
                  type="submit"
                  variant="primary"
                  size="small"
                  disabled={save.isPending}
                >
                  Save
                </Button>
              ) : undefined
            }
          />
        </fieldset>
      </form>
    </Card>
  );
};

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
