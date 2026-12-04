"use client";

import { Icon } from "@/components/icon";
import {
  NAME_MAX,
  NAME_PATTERN
} from "@/components/service/service-form-parts";
import { CardFoot } from "@/components/settings/layout";
import { Alert } from "@/components/ui/alert";
import { Button } from "@/components/ui/button";
import { CardHeader } from "@/components/ui/card";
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
      label="Project name"
      hint={`Lower case letters, digits and dashes, starting with a letter, at most ${NAME_MAX}, such as payments.`}
      name="name"
      htmlFor="project-name"
      errors={errors}
    >
      <input
        type="text"
        id="project-name"
        name="name"
        required
        maxLength={NAME_MAX}
        pattern={NAME_PATTERN}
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
      className="min-w-0 flex-[2_1_520px] rounded-card border border-line bg-canvas"
    >
      <CardHeader
        title={
          <>
            <Icon name="empty" />
            Create an empty project
          </>
        }
      />
      <div className="flex flex-col gap-4 p-4">
        <ProjectNameField errors={errors} />
        {error && (
          <Alert tone="bad">
            <p>{error}</p>
          </Alert>
        )}
      </div>
      <CardFoot
        action={
          <Button
            type="submit"
            variant="primary"
            disabled={create.isPending || create.isSuccess}
          >
            Create project
          </Button>
        }
      >
        <span>Nothing runs until you add a service.</span>
      </CardFoot>
    </form>
  );
};
