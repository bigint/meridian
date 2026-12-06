import { useRef, useState } from "react";
import { Avatar } from "@/components/avatar";
import { degrees, MiniMap } from "@/components/map/world";
import { Alert } from "@/components/ui/alert";
import { Button } from "@/components/ui/button";
import { Card, CardBody, CardFooter, CardHeader } from "@/components/ui/card";
import { Field } from "@/components/ui/field";
import {
  field,
  onSubmit,
  type Problems,
  problemsOf,
  useAction
} from "@/lib/api/action";
import { toSentence } from "@/lib/text";
import { saveLocation, saveUser } from "./changes";

type HubLocation = {
  location_name: string | null;
  latitude: number | null;
  longitude: number | null;
};

// OtherProblems shows what a form's fields don't: the API's sentence, and any
// error under a name the form has no field for.
const OtherProblems = ({
  state,
  fields
}: {
  state: Problems;
  fields: Record<string, string>;
}) => {
  const others = Object.entries(state.errors ?? {}).filter(
    ([name]) => !(name in fields)
  );
  if (!state.error && others.length === 0) return null;
  return (
    <Alert tone="bad">
      {state.error && <p>{state.error}</p>}
      {others.map(([name, messages]) => (
        <p key={name}>
          {name === "base" ? "" : `${name} `}
          {toSentence(messages)}
        </p>
      ))}
    </Alert>
  );
};

// GeneralCard is where Meridian runs: the place the map draws as the hub.
export const GeneralCard = ({ location }: { location: HubLocation }) => {
  const save = useAction({
    run: saveLocation,
    done: () => ({ notice: "Settings saved." })
  });
  const state = problemsOf(save.error);
  const [lat, setLat] = useState(location.latitude?.toString() ?? "");
  const [long, setLong] = useState(location.longitude?.toString() ?? "");
  return (
    <Card
      as="section"
      id="general"
      aria-labelledby="h-general"
      className="min-w-0"
    >
      <CardHeader id="h-general" title="Meridian's location">
        <span className="text-xs font-normal text-ink-muted">
          the hub on the map
        </span>
      </CardHeader>
      <form onSubmit={onSubmit((fields) => save.mutate(fields))}>
        <CardBody>
          <OtherProblems
            state={state}
            fields={{ location_name: "", latitude: "", longitude: "" }}
          />
          <div className="flex flex-wrap items-start gap-5">
            <div className="flex flex-[1_1_320px] flex-col gap-3">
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
              <div className="grid max-w-112 grid-cols-2 gap-3">
                <Field label="Latitude" name="latitude" errors={state.errors}>
                  <input
                    type="number"
                    name="latitude"
                    id="latitude"
                    className="font-mono"
                    step="any"
                    min={-90}
                    max={90}
                    inputMode="decimal"
                    placeholder="50.11"
                    defaultValue={lat}
                    onChange={(e) => setLat(e.currentTarget.value)}
                  />
                </Field>
                <Field label="Longitude" name="longitude" errors={state.errors}>
                  <input
                    type="number"
                    name="longitude"
                    id="longitude"
                    className="font-mono"
                    step="any"
                    min={-180}
                    max={180}
                    inputMode="decimal"
                    placeholder="8.68"
                    defaultValue={long}
                    onChange={(e) => setLong(e.currentTarget.value)}
                  />
                </Field>
              </div>
            </div>
            <MiniMap
              latitude={degrees(lat)}
              longitude={degrees(long)}
              what="Hub"
            />
          </div>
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

// AccountCard is the signed-in person's name, email address and password.
export const AccountCard = ({
  user
}: {
  user: { name: string | null; email_address: string; display_name: string };
}) => {
  // Saving refreshes every read, the top bar's name with them.
  // The passwords never ride in the mutation's variables (React Query keeps
  // those): run reads them from their inputs and empties the inputs once the
  // answer is in, success or not.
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
      <CardHeader id="h-settings-account" title="Your account">
        <span className="text-xs font-normal text-ink-muted">
          the only account on this Meridian
        </span>
      </CardHeader>
      {/* POST, so a submit before the page is ready never puts the
          password in the address. */}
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
          <OtherProblems
            state={state}
            fields={{
              name: "",
              email_address: "",
              password: "",
              current_password: ""
            }}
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
