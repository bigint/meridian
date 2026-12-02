"use client"

import { useActionState } from "react"
import { ErrorSummary } from "@/components/form-errors"
import { AlertBox } from "@/components/page"
import type { FormState } from "@/lib/api/action"
import { saveAccount, saveUser } from "./actions"
import { Button } from "@/components/ui/button"
import { Field, Fields } from "@/components/ui/field"

const initial: FormState = {}

const accountLabels: Record<string, string> = {
  location_name: "Location name",
  latitude: "Latitude",
  longitude: "Longitude",
}

const userLabels: Record<string, string> = {
  name: "Name",
  email_address: "Email address",
  password: "Password",
}

type Account = {
  location_name: string | null
  latitude: number | null
  longitude: number | null
}

function ErrorBox({ error }: { error?: string }) {
  if (!error) return null
  return (
    <AlertBox tone="bad">
      <p>{error}</p>
    </AlertBox>
  )
}

export function AccountForm({ account }: { account: Account }) {
  const [state, action] = useActionState(saveAccount, initial)
  const values = state.values ?? {
    location_name: account.location_name ?? "",
    latitude: account.latitude?.toString() ?? "",
    longitude: account.longitude?.toString() ?? "",
  }
  return (
    <form action={action} className="stack-l">
      <ErrorBox error={state.error} />
      <ErrorSummary errors={state.errors} labels={accountLabels} />
      <div className="card">
        <div className="card__header">Where Meridian runs</div>
        <div className="card__body">
          <p className="txt-small txt-muted">
            The map draws agent reports flowing into this place and deploys
            flowing out of it.
          </p>
          <Fields layout="columns">
            <Field label="Place" name="location_name" errors={state.errors}>
              <input
                type="text"
                name="location_name"
                id="location_name"
                placeholder="Singapore"
                defaultValue={values.location_name}
              />
            </Field>
            <Field label="Latitude" name="latitude" errors={state.errors}>
              <input
                type="number"
                name="latitude"
                id="latitude"
                step="any"
                min={-90}
                max={90}
                placeholder="1.35"
                defaultValue={values.latitude}
              />
            </Field>
            <Field label="Longitude" name="longitude" errors={state.errors}>
              <input
                type="number"
                name="longitude"
                id="longitude"
                step="any"
                min={-180}
                max={180}
                placeholder="103.82"
                defaultValue={values.longitude}
              />
            </Field>
          </Fields>
        </div>
      </div>
      <div>
        <Button type="submit" variant="primary">
          Save
        </Button>
      </div>
    </form>
  )
}

export function UserForm({
  user,
}: {
  user: { name: string; email_address: string }
}) {
  const [state, action] = useActionState(saveUser, initial)
  const values = state.values ?? user
  return (
    <form action={action} className="stack-l">
      <ErrorBox error={state.error} />
      <ErrorSummary errors={state.errors} labels={userLabels} />
      <div className="card">
        <div className="card__header">Your account</div>
        <div className="card__body">
          <Fields>
            <Field label="Name" name="name" errors={state.errors}>
              <input
                type="text"
                name="name"
                id="name"
                defaultValue={values.name}
              />
            </Field>
            <Field label="Email" name="email_address" errors={state.errors}>
              <input
                type="email"
                name="email_address"
                id="email_address"
                required
                autoComplete="email"
                defaultValue={values.email_address}
              />
            </Field>
            <Field
              label="New password"
              hint="Leave blank to keep the current one. A new password signs you out everywhere else."
              name="password"
              errors={state.errors}
            >
              <input
                type="password"
                name="password"
                id="password"
                autoComplete="new-password"
                minLength={12}
                maxLength={72}
              />
            </Field>
          </Fields>
        </div>
      </div>
      <div>
        <Button type="submit" variant="primary">
          Save account
        </Button>
      </div>
    </form>
  )
}
