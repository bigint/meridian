"use client";

import { useState } from "react";
import { CardBody, CardFoot, SettingsCard } from "@/components/settings/layout";
import { Alert } from "@/components/ui/alert";
import { Button } from "@/components/ui/button";
import { ConfirmDialog } from "@/components/ui/confirm-dialog";
import { field, onSubmit, problemsOf, useAction } from "@/lib/api/action";
import { pluralize } from "@/lib/text";
import { renameProject } from "../../../../changes";
import { ProjectNameField } from "../../../../project-form";

// How many services' private names the confirm lists before "and n more".
const LISTED = 5;

// NameCard renames a project. Its services see the name, in
// MERIDIAN_PROJECT_NAME and in their private names
// (<service>.<project>.internal), so they restart with the new one at once:
// with services, it asks first and says which names change.
export const NameCard = ({
  id,
  name,
  services
}: {
  id: number;
  name: string;
  // The names of its services.
  services: string[];
}) => {
  const save = useAction({
    run: (form: FormData) => renameProject(id, form),
    done: () => ({ notice: "Project renamed." })
  });
  // The form as sent, while the confirm is open.
  const [asking, setAsking] = useState<FormData | null>(null);
  // The name it asks about, kept after it closes so the closing dialog
  // still says it.
  const [next, setNext] = useState("");
  const { error, errors } = problemsOf(save.error);
  const more = services.length - LISTED;
  return (
    <SettingsCard id="name" title="Name">
      <form
        onSubmit={onSubmit((fields) => {
          const wanted = field(fields, "name").trim();
          if (services.length > 0 && wanted !== name) {
            setNext(wanted);
            setAsking(fields);
          } else {
            save.mutate(fields);
          }
        })}
      >
        <CardBody>
          {error && (
            <Alert tone="bad">
              <p>{error}</p>
            </Alert>
          )}
          <div className="max-w-112">
            <ProjectNameField errors={errors} defaultValue={name} />
          </div>
        </CardBody>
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
        >
          {services.length > 0 && (
            <span>
              Its services restart at once, with the new{" "}
              <code>MERIDIAN_PROJECT_NAME</code> and private names.
            </span>
          )}
        </CardFoot>
      </form>
      <ConfirmDialog
        open={asking !== null}
        onCancel={() => setAsking(null)}
        title={`Rename ${name} to ${next}?`}
        detail={
          <>
            Every service restarts now, and its private name changes. Update any
            variable that uses the old names.
            {services.slice(0, LISTED).map((s) => (
              <span key={s} className="mt-1 block font-mono">
                {s}.{name}.internal → {s}.{next}.internal
              </span>
            ))}
            {more > 0 && (
              <span className="mt-1 block">
                and {pluralize(more, "more service")}
              </span>
            )}
          </>
        }
        confirmLabel="Rename project"
        onConfirm={() => {
          if (asking) save.mutate(asking);
        }}
      />
    </SettingsCard>
  );
};
