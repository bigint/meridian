import { useState } from "react";
import { Alert } from "@/components/ui/alert";
import { Button } from "@/components/ui/button";
import { Card, CardBody, CardFooter, CardHeader } from "@/components/ui/card";
import { ConfirmDialog } from "@/components/ui/confirm-dialog";
import { field, onSubmit, problemsOf, useAction } from "@/lib/api/action";
import { renameProject } from "../../../../changes";
import { ProjectNameField } from "../../../../project-form";

// NameCard renames a project. Its services see the name, in
// MERIDIAN_PROJECT_NAME, so they restart with the new one at once: with
// services, it asks first. Their private names
// (<service>.meridian.internal) don't have it, so they stay.
export const NameCard = ({
  id,
  name,
  services
}: {
  id: string;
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
  return (
    <Card as="section" id="name" aria-labelledby="h-name" className="min-w-0">
      <CardHeader id="h-name" title="Name" />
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
        >
          {services.length > 0 && (
            <span>
              Its services restart at once, with the new{" "}
              <code>MERIDIAN_PROJECT_NAME</code>.
            </span>
          )}
        </CardFooter>
      </form>
      <ConfirmDialog
        open={asking !== null}
        onCancel={() => setAsking(null)}
        title={`Rename ${name} to ${next}?`}
        detail={
          <>
            Every service restarts now, with the new{" "}
            <code>MERIDIAN_PROJECT_NAME</code>. Private names stay as they are.
          </>
        }
        confirmLabel="Rename project"
        onConfirm={() => {
          if (asking) save.mutate(asking);
        }}
      />
    </Card>
  );
};
