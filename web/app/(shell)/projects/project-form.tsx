"use client";

import { Icon } from "@/components/icon";
import { AlertBox } from "@/components/page";
import { Button } from "@/components/ui/button";
import { CardFooter } from "@/components/ui/card";
import { Field } from "@/components/ui/field";
import { onSubmit, problemsOf, useAction } from "@/lib/api/action";
import { createProject } from "./changes";

// ProjectNameField is a project's name, as making one and renaming one
// ask for it.
export const ProjectNameField = ({
  errors,
  defaultValue
}: {
  errors: Record<string, string[]> | undefined;
  defaultValue?: string;
}) => {
  return (
    <Field
      label="Name"
      hint="Lower case letters, digits and dashes, such as payments."
      name="name"
      errors={errors}
    >
      <input
        type="text"
        id="name"
        name="name"
        required
        placeholder="payments"
        defaultValue={defaultValue}
      />
    </Field>
  );
};

// ProjectForm makes an empty project and opens it.
export const ProjectForm = () => {
  const create = useAction({
    run: createProject,
    done: (project) => ({
      notice: "Project made. Add its first service.",
      to: `/projects/${project.id}`
    })
  });
  const { error, errors } = problemsOf(create.error);
  return (
    <form
      onSubmit={onSubmit((fields) => create.mutate(fields))}
      className="min-w-0 flex-[2_1_520px] rounded-tile border border-line bg-canvas"
    >
      <div className="flex items-center gap-2 border-b border-line px-4 py-2.5 font-medium">
        <Icon name="empty" />
        Create an empty project
      </div>
      <div className="flex flex-col gap-4 p-4">
        <ProjectNameField errors={errors} />
        {error && (
          <AlertBox tone="bad">
            <p>{error}</p>
          </AlertBox>
        )}
      </div>
      <CardFooter>
        <div className="flex flex-wrap items-center gap-3">
          <span>Nothing runs until you add a service.</span>
          <Button
            type="submit"
            variant="primary"
            className="ms-auto"
            disabled={create.isPending || create.isSuccess}
          >
            Create project
          </Button>
        </div>
      </CardFooter>
    </form>
  );
};
