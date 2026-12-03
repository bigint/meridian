"use client";

import { useRef, useState } from "react";
import { Avatar } from "@/components/avatar";
import { AlertBox } from "@/components/page";
import { HubMap } from "@/components/settings/hub-map";
import { CardBody, CardFoot, SettingsCard } from "@/components/settings/layout";
import { Button } from "@/components/ui/button";
import { Field } from "@/components/ui/field";
import {
  field,
  onSubmit,
  type Problems,
  problemsOf,
  useAction
} from "@/lib/api/action";
import { toSentence } from "@/lib/text";
import { saveAccount, saveUser } from "./changes";

type Account = {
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
    <AlertBox tone="bad">
      {state.error && <p>{state.error}</p>}
      {others.map(([name, messages]) => (
        <p key={name}>
          {name === "base" ? "" : `${name} `}
          {toSentence(messages)}
        </p>
      ))}
    </AlertBox>
  );
};

// degrees reads a typed coordinate for the map: null when blank or not a
// number.
const degrees = (text: string): number | null => {
  if (text.trim() === "") return null;
  const n = Number(text);
  return Number.isFinite(n) ? n : null;
};

// GeneralCard is where Meridian runs: the place the map draws as the hub.
export const GeneralCard = ({ account }: { account: Account }) => {
  const save = useAction({
    run: saveAccount,
    done: () => ({ notice: "Settings saved." })
  });
  const state = problemsOf(save.error);
  const [lat, setLat] = useState(account.latitude?.toString() ?? "");
  const [long, setLong] = useState(account.longitude?.toString() ?? "");
  return (
    <SettingsCard
      id="general"
      title="Where Meridian runs"
      end="the hub on the map"
    >
      <form onSubmit={onSubmit((fields) => save.mutate(fields))}>
        <CardBody>
          <OtherProblems
            state={state}
            fields={{ location_name: "", latitude: "", longitude: "" }}
          />
          <div className="flex flex-wrap items-start gap-5">
            <div className="flex flex-[1_1_320px] flex-col gap-3">
              <Field
                label="Place"
                hint="Shown as the hub on the map."
                name="location_name"
                errors={state.errors}
              >
                <input
                  type="text"
                  name="location_name"
                  id="location_name"
                  placeholder="Frankfurt"
                  defaultValue={account.location_name ?? ""}
                />
              </Field>
              <div className="grid max-w-112 grid-cols-[repeat(auto-fit,minmax(140px,1fr))] gap-3">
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
            <HubMap latitude={degrees(lat)} longitude={degrees(long)} />
          </div>
        </CardBody>
        <CardFoot>
          <Button
            type="submit"
            variant="primary"
            size="small"
            disabled={save.isPending}
          >
            Save
          </Button>
          <span>Servers set their own place on their pages.</span>
        </CardFoot>
      </form>
    </SettingsCard>
  );
};

// AccountCard is the signed-in person's name, email address and password.
export const AccountCard = ({
  user
}: {
  user: { name: string; email_address: string; display_name: string };
}) => {
  // Saving refreshes every read, the top bar's name with them.
  // The new password never rides in the mutation's variables (React Query
  // keeps those): run reads it from the input and empties the input once
  // the answer is in, success or not.
  const password = useRef<HTMLInputElement>(null);
  const save = useAction({
    run: async (user: { name: string; email_address: string }) => {
      const input = password.current;
      try {
        await saveUser({ ...user, password: input?.value ?? "" });
      } finally {
        if (input) input.value = "";
      }
    },
    done: () => ({ notice: "Account saved." })
  });
  const state = problemsOf(save.error);
  return (
    <SettingsCard
      id="account"
      title="Your account"
      end="the only account on this Meridian"
    >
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
            fields={{ name: "", email_address: "", password: "" }}
          />
          <div className="flex items-center gap-3">
            <Avatar name={user.display_name || user.name} />
            <div>
              <div className="font-medium">
                {user.display_name || user.name}
              </div>
              <div className="text-xs text-ink-muted">{user.email_address}</div>
            </div>
          </div>
          <Field label="Name" name="name" errors={state.errors}>
            <input
              type="text"
              name="name"
              id="name"
              autoComplete="name"
              defaultValue={user.name}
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
            hint="12–72 characters. Changing it signs you out everywhere else."
            name="password"
            errors={state.errors}
          >
            <input
              ref={password}
              type="password"
              name="password"
              id="password"
              autoComplete="new-password"
              placeholder="Leave empty to keep the current one"
              minLength={12}
              maxLength={72}
            />
          </Field>
        </CardBody>
        <CardFoot>
          <Button
            type="submit"
            variant="primary"
            size="small"
            disabled={save.isPending}
          >
            Save account
          </Button>
        </CardFoot>
      </form>
    </SettingsCard>
  );
};
