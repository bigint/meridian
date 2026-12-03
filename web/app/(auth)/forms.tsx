"use client"

import { useMutation, useQuery } from "@tanstack/react-query"
import { redirect, useSearchParams } from "next/navigation"
import { ErrorSummary } from "@/components/form-errors"
import { AlertBox, PageTitle } from "@/components/page"
import { Pending } from "@/components/pending"
import { clear, onSubmit, problemsOf } from "@/lib/api/action"
import { isStatus } from "@/lib/api/client"
import { queries } from "@/lib/api/queries"
import { startOver } from "@/lib/api/query-client"
import { safeReturnTo } from "@/lib/return-to"
import { Button } from "@/components/ui/button"
import { Field, Fields } from "@/components/ui/field"
import { firstRun, signIn } from "./changes"

// The labels that start a field's error message: "Password is too short".
const labels: Record<string, string> = {
  setup_code: "Setup code",
  name: "Name",
  email_address: "Email address",
  password: "Password",
}

// The sign-in page. While first run is open there is no one to sign in, so
// it goes there instead.
export function SignIn() {
  const opening = useQuery(queries.firstRun())
  const returnTo = safeReturnTo(useSearchParams().get("return_to"))
  if (opening.data?.open) redirect("/first_run")
  if (!opening.data) return <Pending queries={[opening]} />
  return (
    <>
      <PageTitle>Sign in</PageTitle>
      <SignInForm returnTo={returnTo} />
    </>
  )
}

function SignInForm({ returnTo }: { returnTo: string }) {
  const session = useMutation({
    mutationFn: signIn,
    meta: { signingIn: true },
    onSuccess: () => startOver(returnTo),
  })
  const { error } = problemsOf(session.error)
  return (
    <>
      {error && (
        <AlertBox tone="bad">
          <p>{error}</p>
        </AlertBox>
      )}
      <form
        onSubmit={onSubmit((fields, form) =>
          session.mutate(fields, { onError: () => clear(form, "password") }),
        )}
      >
        <Fields>
          <Field label="Email" name="email_address">
            <input
              type="email"
              name="email_address"
              id="email_address"
              required
              autoFocus
              autoComplete="username"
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
          <Button
            type="submit"
            variant="primary"
            block
            disabled={session.isPending || session.isSuccess}
          >
            Sign in
          </Button>
        </Fields>
      </form>
    </>
  )
}

// The first-run page: it makes the one account, once. When there is one
// already, it goes to the Board.
export function FirstRun() {
  const opening = useQuery(queries.firstRun())
  if (opening.data && !opening.data.open) redirect("/")
  if (!opening.data) return <Pending queries={[opening]} />
  return (
    <>
      <div className="flex flex-col gap-1">
        <PageTitle>Welcome to Meridian</PageTitle>
        <p className="text-ink-muted">Create your account.</p>
      </div>
      <FirstRunForm />
    </>
  )
}

function FirstRunForm() {
  const create = useMutation({
    mutationFn: firstRun,
    meta: { signingIn: true },
    onSuccess: () => startOver("/projects"),
    // 409: someone else got there first, and first run is closed.
    onError: (error) => {
      if (isStatus(error, 409)) startOver("/")
    },
  })
  const { error, errors } = problemsOf(create.error)
  return (
    <>
      {error && (
        <AlertBox tone="bad">
          <p>{error}</p>
        </AlertBox>
      )}
      <form
        onSubmit={onSubmit((fields, form) =>
          // The setup code and the password are never left in the form.
          create.mutate(fields, {
            onError: () => clear(form, "setup_code", "password"),
          }),
        )}
      >
        <Fields>
          <ErrorSummary errors={errors} labels={labels} />
          <Field
            label="Setup code"
            hint={
              <>
                Proves you have access to the server. The installer printed it;
                to see it again, run{" "}
                <code>docker exec meridian meridian setup-code</code> on the
                server.
              </>
            }
            name="setup_code"
            errors={errors}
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
          <Field label="Name" name="name" errors={errors}>
            <input type="text" name="name" id="name" autoFocus />
          </Field>
          <Field label="Email" name="email_address" errors={errors}>
            <input
              type="email"
              name="email_address"
              id="email_address"
              required
              autoComplete="username"
            />
          </Field>
          <Field
            label="Password"
            hint="At least 12 characters."
            name="password"
            errors={errors}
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
          <Button
            type="submit"
            variant="primary"
            block
            disabled={create.isPending || create.isSuccess}
          >
            Create account
          </Button>
        </Fields>
      </form>
    </>
  )
}
