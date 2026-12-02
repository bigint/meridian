"use client"

import { useActionState } from "react"
import { ErrorSummary, FieldErrors } from "@/components/form-errors"
import { AlertBox } from "@/components/page"
import type { FormState } from "@/lib/api/action"
import { firstRun, signIn } from "./actions"
import { Button } from "@/components/ui/button"

const initial: FormState = {}

// The labels that start a field's error message: "Password is too short".
const labels: Record<string, string> = {
  setup_code: "Setup code",
  name: "Name",
  email_address: "Email address",
  password: "Password",
}

export function SignInForm({ returnTo }: { returnTo: string }) {
  const [state, action] = useActionState(signIn, initial)
  return (
    <>
      {state.error && (
        <AlertBox tone="bad">
          <p>{state.error}</p>
        </AlertBox>
      )}
      <form action={action} className="fields">
        <input type="hidden" name="return_to" value={returnTo} />
        <div className="field">
          <label htmlFor="email_address">Email</label>
          <input
            type="email"
            name="email_address"
            id="email_address"
            required
            autoFocus
            autoComplete="username"
            defaultValue={state.values?.email_address}
          />
        </div>
        <div className="field">
          <label htmlFor="password">Password</label>
          <input
            type="password"
            name="password"
            id="password"
            required
            autoComplete="current-password"
            maxLength={72}
          />
        </div>
        <Button type="submit" variant="primary" block>
          Sign in
        </Button>
      </form>
    </>
  )
}

export function FirstRunForm() {
  const [state, action] = useActionState(firstRun, initial)
  const values = state.values
  return (
    <>
      {state.error && (
        <AlertBox tone="bad">
          <p>{state.error}</p>
        </AlertBox>
      )}
      <form action={action} className="fields">
        <ErrorSummary errors={state.errors} labels={labels} />
        <div className="field">
          <label htmlFor="setup_code">Setup code</label>
          <input
            type="text"
            name="setup_code"
            id="setup_code"
            required
            autoComplete="off"
            spellCheck={false}
            className="mono"
          />
          <p className="field__hint">
            Proves you have access to the server. Find it in Meridian&apos;s log
            (<code>kamal app logs | grep &quot;setup code&quot;</code>), or run{" "}
            <code>meridian setup-code</code> on the server.
          </p>
          <FieldErrors errors={state.errors} name="setup_code" />
        </div>
        <div className="field">
          <label htmlFor="name">Name</label>
          <input
            type="text"
            name="name"
            id="name"
            autoFocus
            defaultValue={values?.name}
          />
          <FieldErrors errors={state.errors} name="name" />
        </div>
        <div className="field">
          <label htmlFor="email_address">Email</label>
          <input
            type="email"
            name="email_address"
            id="email_address"
            required
            autoComplete="username"
            defaultValue={values?.email_address}
          />
          <FieldErrors errors={state.errors} name="email_address" />
        </div>
        <div className="field">
          <label htmlFor="password">Password</label>
          <input
            type="password"
            name="password"
            id="password"
            required
            autoComplete="new-password"
            minLength={12}
            maxLength={72}
          />
          <p className="field__hint">At least 12 characters.</p>
          <FieldErrors errors={state.errors} name="password" />
        </div>
        <Button type="submit" variant="primary" block>
          Create account
        </Button>
      </form>
    </>
  )
}
