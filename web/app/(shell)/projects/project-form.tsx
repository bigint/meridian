"use client"

import { AlertBox } from "@/components/page"
import { onSubmit, problemsOf, useAction } from "@/lib/api/action"
import { createProject } from "./changes"
import { Button } from "@/components/ui/button"
import { Field } from "@/components/ui/field"

// ProjectForm makes an empty project and opens it.
export function ProjectForm() {
  const create = useAction({
    run: createProject,
    then: (project) => ({
      notice: "Project made. Add its first service.",
      to: `/projects/${project.id}`,
    }),
  })
  const { error, errors } = problemsOf(create.error)
  return (
    <form
      onSubmit={onSubmit((fields) => create.mutate(fields))}
      className="flex flex-col gap-3"
    >
      <Field
        label="Name"
        hint="Lower case letters, digits and dashes, such as shop."
        name="name"
        errors={errors}
      >
        <input type="text" id="name" name="name" required placeholder="shop" />
      </Field>
      {error && (
        <AlertBox tone="bad">
          <p>{error}</p>
        </AlertBox>
      )}
      <div>
        <Button
          type="submit"
          variant="primary"
          disabled={create.isPending || create.isSuccess}
        >
          Create project
        </Button>
      </div>
    </form>
  )
}
