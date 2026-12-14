import { useRef } from "react";
import { Avatar } from "@/components/avatar";
import { FormProblems } from "@/components/form-errors";
import { CoordinateFields } from "@/components/map/coordinate-fields";
import { Button } from "@/components/ui/button";
import { Card, CardBody, CardFooter, CardHeader } from "@/components/ui/card";
import { Field } from "@/components/ui/field";
import { field, onSubmit, problemsOf, useAction } from "@/lib/api/action";
import { saveLocation, saveUser } from "./changes";

type HubLocation = {
  location_name: string | null;
  latitude: number | null;
  longitude: number | null;
};

export const GeneralCard = ({ location }: { location: HubLocation }) => {
  const save = useAction({
    run: saveLocation,
    done: () => ({ notice: "Settings saved." })
  });
  const state = problemsOf(save.error);
  return (
    <Card
      as="section"
      id="general"
      aria-labelledby="h-general"
      className="min-w-0"
    >
      <CardHeader id="h-general" title="Meridian's location" />
      <form onSubmit={onSubmit((fields) => save.mutate(fields))}>
        <CardBody>
          <FormProblems
            error={save.error}
            fields={["location_name", "latitude", "longitude"]}
          />
          <CoordinateFields
            latitude={location.latitude}
            longitude={location.longitude}
            errors={state.errors}
            what="Hub"
            before={
              <Field
                label="Location"
                hint="Shown as the hub on the map."
                name="location_name"
                errors={state.errors}
              >
                <input
                  type="text"
                  name="location_name"
                  id="location_name"
                  placeholder="Frankfurt"
                  defaultValue={location.location_name ?? ""}
                />
              </Field>
            }
          />
        </CardBody>
        <CardFooter
          action={
            <Button
              type="submit"
              variant="primary"
              size="small"
              disabled={save.isPending}
            >
              Save
            </Button>
          }
        >
          Servers set their own location in their settings.
        </CardFooter>
      </form>
    </Card>
  );
};

export const AccountCard = ({
  user
}: {
  user: { name: string | null; email_address: string; display_name: string };
}) => {
  // Passwords never ride in mutation variables (React Query keeps those): run reads and clears the inputs.
  const password = useRef<HTMLInputElement>(null);
  const current = useRef<HTMLInputElement>(null);
  const save = useAction({
    run: async (user: { name: string; email_address: string }) => {
      const input = password.current;
      const now = current.current;
      try {
        await saveUser({
          ...user,
          password: input?.value ?? "",
          current_password: now?.value ?? ""
        });
      } finally {
        if (input) input.value = "";
        if (now) now.value = "";
      }
    },
    done: () => ({ notice: "Account saved." })
  });
  const state = problemsOf(save.error);
  return (
    <Card
      as="section"
      id="settings-account"
      aria-labelledby="h-settings-account"
      className="min-w-0"
    >
      <CardHeader id="h-settings-account" title="Your account" />
      {/* POST, so an early submit never puts the password in the URL. */}
      <form
        method="post"
        onSubmit={onSubmit((fields) =>
          save.mutate({
            name: field(fields, "name"),
            email_address: field(fields, "email_address")
          })
        )}
      >
        <CardBody>
          <FormProblems
            error={save.error}
            fields={["name", "email_address", "password", "current_password"]}
          />
          <div className="flex items-center gap-3">
            <Avatar name={user.display_name} email={user.email_address} />
            <div>
              <div className="font-medium">{user.display_name}</div>
              <div className="text-xs text-ink-muted">{user.email_address}</div>
            </div>
          </div>
          <Field label="Name" name="name" errors={state.errors}>
            <input
              type="text"
              name="name"
              id="name"
              autoComplete="name"
              defaultValue={user.name ?? ""}
            />
          </Field>
          <Field
            label="Email"
            hint="You sign in with it."
            name="email_address"
            errors={state.errors}
          >
            <input
              type="email"
              name="email_address"
              id="email_address"
              required
              autoComplete="username"
              defaultValue={user.email_address}
            />
          </Field>
          <Field
            label="New password"
            hint="Leave empty to keep your current password. A new one is 12–72 characters, and signs you out everywhere else."
            name="password"
            errors={state.errors}
          >
            <input
              ref={password}
              type="password"
              name="password"
              id="password"
              autoComplete="new-password"
              minLength={12}
              maxLength={72}
            />
          </Field>
          <Field
            label="Current password"
            hint="Needed to change your email or password."
            name="current_password"
            errors={state.errors}
          >
            <input
              ref={current}
              type="password"
              name="current_password"
              id="current_password"
              autoComplete="current-password"
            />
          </Field>
        </CardBody>
        <CardFooter
          action={
            <Button
              type="submit"
              variant="primary"
              size="small"
              disabled={save.isPending}
            >
              Save
            </Button>
          }
        />
      </form>
    </Card>
  );
};
