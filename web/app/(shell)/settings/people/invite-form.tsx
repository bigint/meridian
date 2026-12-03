"use client"

import { useActionState } from "react"
import { CodeBlock } from "@/components/code-block"
import { AlertBox } from "@/components/page"
import { createInvite, type InviteState } from "./actions"
import { Button } from "@/components/ui/button"
import { Field } from "@/components/ui/field"

const initial: InviteState = {}

export function InviteForm() {
  const [state, action, pending] = useActionState(createInvite, initial)
  return (
    <>
      {state.url && (
        <AlertBox tone="warn" title={`Send this link to ${state.email}`}>
          <p>
            It works once, for 7 days. Meridian sends no email and can&apos;t
            show the link again.
          </p>
          <CodeBlock code={state.url} label="Invite link" />
        </AlertBox>
      )}
      <form action={action} className="flex flex-col gap-3">
        <Field label="Email" name="email" errors={state.errors}>
          <input
            type="email"
            id="email"
            name="email"
            required
            placeholder="grace@example.com"
            defaultValue={state.url ? "" : state.values?.email}
            key={state.url ?? "form"}
          />
        </Field>
        {state.error && (
          <AlertBox tone="bad">
            <p>{state.error}</p>
          </AlertBox>
        )}
        <div>
          <Button type="submit" variant="primary" disabled={pending}>
            Create invite link
          </Button>
        </div>
      </form>
    </>
  )
}
