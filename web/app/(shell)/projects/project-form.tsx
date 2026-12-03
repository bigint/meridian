"use client"

import { useActionState } from "react"
import { AlertBox } from "@/components/page"
import type { FormState } from "@/lib/api/action"
import { Button } from "@/components/ui/button"
import { Field } from "@/components/ui/field"
import { createProject } from "./actions"

const initial: FormState = {}

export function ProjectForm() {
  const [state, action, pending] = useActionState(createProject, initial)
  return (
    <form action={action} className="flex flex-col gap-3">
      <Field
        label="Name"
        hint="Lower case letters, digits and dashes, such as shop."
        name="name"
        errors={state.errors}
      >
        <input
          type="text"
          id="name"
          name="name"
          required
          placeholder="shop"
          defaultValue={state.values?.name}
        />
      </Field>
      {state.error && (
        <AlertBox tone="bad">
          <p>{state.error}</p>
        </AlertBox>
      )}
      <div>
        <Button type="submit" variant="primary" disabled={pending}>
          Create project
        </Button>
      </div>
    </form>
  )
}
