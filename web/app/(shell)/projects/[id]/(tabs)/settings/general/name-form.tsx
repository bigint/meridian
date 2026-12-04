"use client";

import { CardBody, CardFoot, SettingsCard } from "@/components/settings/layout";
import { Alert } from "@/components/ui/alert";
import { Button } from "@/components/ui/button";
import { onSubmit, problemsOf, useAction } from "@/lib/api/action";
import { renameProject } from "../../../../changes";
import { ProjectNameField } from "../../../../project-form";

// NameCard renames a project. Its services see the name, so they restart
// with the new one.
export const NameCard = ({
  id,
  name,
  services
}: {
  id: number;
  name: string;
  services: number;
}) => {
  const save = useAction({
    run: (form: FormData) => renameProject(id, form),
    done: () => ({ notice: "Project renamed." })
  });
  const { error, errors } = problemsOf(save.error);
  return (
    <SettingsCard id="name" title="Name">
      <form onSubmit={onSubmit((fields) => save.mutate(fields))}>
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
          {services > 0 && (
            <span>
              Its services restart to run with the new{" "}
              <code>MERIDIAN_PROJECT_NAME</code>.
            </span>
          )}
        </CardFoot>
      </form>
    </SettingsCard>
  );
};
