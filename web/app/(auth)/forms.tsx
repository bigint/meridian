"use client"

import { useActionState } from "react"
import { ErrorSummary } from "@/components/form-errors"
import { AlertBox } from "@/components/page"
import type { FormState } from "@/lib/api/action"
import { acceptInvite, firstRun, signIn } from "./actions"
import { Button } from "@/components/ui/button"
import { Field, Fields } from "@/components/ui/field"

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
      <form action={action}>
        <Fields>
          <input type="hidden" name="return_to" value={returnTo} />
          <Field label="Email" name="email_address">
            <input
              type="email"
              name="email_address"
              id="email_address"
              required
              autoFocus
              autoComplete="username"
              defaultValue={state.values?.email_address}
            />
          </Field>
          <Field label="Password" name="password">
            <input
              type="password"
              name="password"
              id="password"
              required
              autoComplete="current-password"
              maxLength={72}
            />
          </Field>
          <Button type="submit" variant="primary" block>
            Sign in
          </Button>
        </Fields>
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
      <form action={action}>
        <Fields>
          <ErrorSummary errors={state.errors} labels={labels} />
          <Field
            label="Setup code"
            hint={
              <>
                Proves you have access to the server. Find it in Meridian&apos;s
                log (
                <code>
                  docker logs meridian-web-VERSION 2&gt;&amp;1 | grep
                  &quot;setup code&quot;
                </code>
                ), or run{" "}
                <code>
                  docker exec meridian-web-VERSION meridian setup-code
                </code>{" "}
                on the server.
              </>
            }
            name="setup_code"
            errors={state.errors}
          >
            <input
              type="text"
              name="setup_code"
              id="setup_code"
              required
              autoComplete="off"
              spellCheck={false}
              className="font-mono"
            />
          </Field>
          <Field label="Name" name="name" errors={state.errors}>
            <input
              type="text"
              name="name"
              id="name"
              autoFocus
              defaultValue={values?.name}
            />
          </Field>
          <Field label="Email" name="email_address" errors={state.errors}>
            <input
              type="email"
              name="email_address"
              id="email_address"
              required
              autoComplete="username"
              defaultValue={values?.email_address}
            />
          </Field>
          <Field
            label="Password"
            hint="At least 12 characters."
            name="password"
            errors={state.errors}
          >
            <input
              type="password"
              name="password"
              id="password"
              required
              autoComplete="new-password"
              minLength={12}
              maxLength={72}
            />
          </Field>
          <Button type="submit" variant="primary" block>
            Create account
          </Button>
        </Fields>
      </form>
    </>
  )
}

export function InviteForm({ token }: { token: string }) {
  const [state, action] = useActionState(acceptInvite, initial)
  return (
    <>
      {state.error && (
        <AlertBox tone="bad">
          <p>{state.error}</p>
        </AlertBox>
      )}
      <form action={action}>
        <Fields>
          <ErrorSummary errors={state.errors} labels={labels} />
          <input type="hidden" name="token" value={token} />
          <Field label="Name" name="name" errors={state.errors}>
            <input
              type="text"
              name="name"
              id="name"
              required
              autoFocus
              autoComplete="name"
              defaultValue={state.values?.name}
            />
          </Field>
          <Field
            label="Password"
            hint="At least 12 characters."
            name="password"
            errors={state.errors}
          >
            <input
              type="password"
              name="password"
              id="password"
              required
              autoComplete="new-password"
              minLength={12}
              maxLength={72}
            />
          </Field>
          <Button type="submit" variant="primary" block>
            Join
          </Button>
        </Fields>
      </form>
    </>
  )
}
