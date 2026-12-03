"use client";

import { ErrorSummary } from "@/components/form-errors";
import { AlertBox } from "@/components/page";
import { Button } from "@/components/ui/button";
import { Card, CardBody, CardHeader } from "@/components/ui/card";
import { Field, Fields } from "@/components/ui/field";
import { clear, onSubmit, problemsOf, useAction } from "@/lib/api/action";
import { saveAccount, saveUser } from "./changes";

const accountLabels: Record<string, string> = {
  location_name: "Location name",
  latitude: "Latitude",
  longitude: "Longitude"
};

const userLabels: Record<string, string> = {
  name: "Name",
  email_address: "Email address",
  password: "Password"
};

type Account = {
  location_name: string | null;
  latitude: number | null;
  longitude: number | null;
};

function ErrorBox({ error }: { error?: string }) {
  if (!error) return null;
  return (
    <AlertBox tone="bad">
      <p>{error}</p>
    </AlertBox>
  );
}

export function AccountForm({ account }: { account: Account }) {
  const save = useAction({
    run: saveAccount,
    done: () => ({ notice: "Settings saved." })
  });
  const state = problemsOf(save.error);
  const values = {
    location_name: account.location_name ?? "",
    latitude: account.latitude?.toString() ?? "",
    longitude: account.longitude?.toString() ?? ""
  };
  return (
    <form
      onSubmit={onSubmit((fields) => save.mutate(fields))}
      className="flex flex-col gap-5"
    >
      <ErrorBox error={state.error} />
      <ErrorSummary errors={state.errors} labels={accountLabels} />
      <Card>
        <CardHeader>Where Meridian runs</CardHeader>
        <CardBody>
          <p className="text-xs text-ink-muted">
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
        </CardBody>
      </Card>
      <div>
        <Button type="submit" variant="primary" disabled={save.isPending}>
          Save
        </Button>
      </div>
    </form>
  );
}

export function UserForm({
  user
}: {
  user: { name: string; email_address: string };
}) {
  // Saving refreshes every read, the top bar's name with them.
  const save = useAction({
    run: saveUser,
    done: () => ({ notice: "Account saved." })
  });
  const state = problemsOf(save.error);
  const values = user;
  return (
    <form
      onSubmit={onSubmit((fields, form) =>
        // The password is never left in the form.
        save.mutate(fields, { onSettled: () => clear(form, "password") })
      )}
      className="flex flex-col gap-5"
    >
      <ErrorBox error={state.error} />
      <ErrorSummary errors={state.errors} labels={userLabels} />
      <Card>
        <CardHeader>Your account</CardHeader>
        <CardBody>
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
        </CardBody>
      </Card>
      <div>
        <Button type="submit" variant="primary" disabled={save.isPending}>
          Save account
        </Button>
      </div>
    </form>
  );
}
