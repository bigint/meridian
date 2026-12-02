"use client"

import { useActionState } from "react"
import { CodeBlock } from "@/components/code-block"
import { FieldErrors } from "@/components/form-errors"
import { AlertBox } from "@/components/page"
import { createToken, type TokenState } from "./actions"
import { Button } from "@/components/ui/button"

const initial: TokenState = {}

export function TokenForm() {
  const [state, action, pending] = useActionState(createToken, initial)
  return (
    <>
      {state.token && (
        <AlertBox tone="warn" title="Copy this token now">
          <p>Meridian keeps only a digest and can&apos;t show it again.</p>
          <CodeBlock code={state.token} label="MERIDIAN_TOKEN" />
        </AlertBox>
      )}
      <form action={action} className="stack">
        <div className="field">
          <label htmlFor="label">Label</label>
          <input
            type="text"
            id="label"
            name="label"
            required
            placeholder="web-1"
            defaultValue={state.token ? "" : state.values?.label}
            key={state.token ?? "form"}
          />
          <FieldErrors errors={state.errors} name="label" />
        </div>
        <label className="check">
          <input type="checkbox" name="fleet" />
          <span>
            Fleet token, shared by many servers{" "}
            <span className="txt-small txt-muted block">
              Meridian tells the servers apart by machine ID. One token per
              server is safer, because revoking it stops only that server.
            </span>
          </span>
        </label>
        {state.error && (
          <p className="field__error" data-testid="field-error">
            {state.error}
          </p>
        )}
        <div>
          <Button type="submit" variant="primary" disabled={pending}>
            Create token
          </Button>
        </div>
      </form>
    </>
  )
}
