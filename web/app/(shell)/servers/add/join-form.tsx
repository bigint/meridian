"use client"

import { useActionState } from "react"
import { CodeBlock } from "@/components/code-block"
import { AlertBox } from "@/components/page"
import { createJoinLine, type JoinLineState } from "../actions"
import { Button } from "@/components/ui/button"
import { Check, Field } from "@/components/ui/field"

const initial: JoinLineState = {}

const roles = [
  {
    value: "node",
    name: "Node",
    detail: "Runs your services' containers.",
  },
  {
    value: "builder",
    name: "Builder",
    detail: "Builds your repositories into images with Railpack.",
  },
  {
    value: "control",
    name: "Control",
    detail: "Runs Meridian itself. Only the first server needs it.",
  },
] as const

export function JoinForm() {
  const [state, action, pending] = useActionState(createJoinLine, initial)
  return (
    <>
      {state.command && (
        <AlertBox tone="warn" title="Run this on the new server, as root">
          <p>It works once, for an hour. Meridian can&apos;t show it again.</p>
          <CodeBlock code={state.command} label="Join command" />
        </AlertBox>
      )}
      <form action={action} className="flex flex-col gap-4">
        <Field label="Roles" name="roles" as="fieldset" errors={state.errors}>
          <div className="flex flex-col gap-2">
            {roles.map((role) => (
              <Check key={role.value}>
                <input
                  type="checkbox"
                  name="role"
                  value={role.value}
                  defaultChecked={role.value === "node"}
                />
                <span>
                  <strong>{role.name}</strong>{" "}
                  <span className="text-ink-muted">{role.detail}</span>
                </span>
              </Check>
            ))}
          </div>
        </Field>
        {state.error && (
          <AlertBox tone="bad">
            <p>{state.error}</p>
          </AlertBox>
        )}
        <div>
          <Button type="submit" variant="primary" disabled={pending}>
            Make join command
          </Button>
        </div>
      </form>
    </>
  )
}
