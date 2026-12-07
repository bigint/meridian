import { Alert } from "@/components/ui/alert";
import { Button } from "@/components/ui/button";
import { Card, CardBody, CardFooter, CardHeader } from "@/components/ui/card";
import { onSubmit, problemsOf, useAction } from "@/lib/api/action";
import { renameProject } from "../../../../changes";
import { ProjectNameField } from "../../../../project-form";

// NameCard renames a project. Its services keep running: nothing in them
// has the name.
export const NameCard = ({ id, name }: { id: string; name: string }) => {
  const save = useAction({
    run: (form: FormData) => renameProject(id, form),
    done: () => ({ notice: "Project renamed." })
  });
  const { error, errors } = problemsOf(save.error);
  return (
    <Card as="section" id="name" aria-labelledby="h-name" className="min-w-0">
      <CardHeader id="h-name" title="Name" />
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
