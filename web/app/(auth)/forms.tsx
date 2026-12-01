"use client"

import { useActionState } from "react"
import { Icon } from "@/components/icon"
import { firstRun, signIn, type FormState } from "./actions"

const initial: FormState = {}

// The labels that start a field's error message: "Password is too short".
const labels: Record<string, string> = {
  setup_code: "Setup code",
  name: "Name",
  email_address: "Email address",
  password: "Password",
}

function Alert({
  title,
  children,
}: {
  title?: string
  children: React.ReactNode
}) {
  return (
    <div className="alert alert--bad" role="alert">
      <Icon name="bad" className="alert__icon" />
      <div className="alert__body">
        {title && <p className="alert__title">{title}</p>}
        {children}
      </div>
    </div>
  )
}

// fullMessages turns field errors into sentences, as Rails' full_messages
// does: "Password is too short".
function fullMessages(errors: Record<string, string[]>): string[] {
  return Object.entries(errors).flatMap(([name, messages]) =>
    messages.map((message) => `${labels[name] ?? name} ${message}`),
  )
}

// ErrorSummary lists every field error above the form, as Rails'
// shared/_errors partial does.
function ErrorSummary({ state }: { state: FormState }) {
  const messages = fullMessages(state.errors ?? {})
  if (messages.length === 0) return null
  const count = `${messages.length} ${messages.length === 1 ? "problem" : "problems"}`
  return (
    <Alert title={`Please fix ${count}`}>
      <ul>
        {messages.map((message) => (
          <li key={message}>{message}</li>
        ))}
      </ul>
    </Alert>
  )
}

function FieldErrors({ state, name }: { state: FormState; name: string }) {
  const messages = state.errors?.[name]
  if (!messages?.length) return null
  return (
    <p className="field__error">
      {fullMessages({ [name]: messages }).join(", ")}
    </p>
  )
}

export function SignInForm({ returnTo }: { returnTo: string }) {
  const [state, action] = useActionState(signIn, initial)
  return (
    <>
      {state.error && (
        <Alert>
          <p>{state.error}</p>
        </Alert>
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
        <button type="submit" className="btn btn--primary btn--block">
          Sign in
        </button>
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
        <Alert>
          <p>{state.error}</p>
        </Alert>
      )}
      <form action={action} className="fields">
        <ErrorSummary state={state} />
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
          <FieldErrors state={state} name="setup_code" />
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
          <FieldErrors state={state} name="name" />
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
          <FieldErrors state={state} name="email_address" />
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
          <FieldErrors state={state} name="password" />
        </div>
        <button type="submit" className="btn btn--primary btn--block">
          Create account
        </button>
      </form>
    </>
  )
}
