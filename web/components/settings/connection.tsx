"use client";

import { useEffect, useRef, useState } from "react";
import { Icon } from "@/components/icon";
import { AlertBox, Badge } from "@/components/page";
import { Button } from "@/components/ui/button";
import { Facts } from "@/components/ui/facts";
import { Field } from "@/components/ui/field";
import { Reveal } from "@/components/ui/reveal";
import { field, onSubmit, problemsOf, useAction } from "@/lib/api/action";
import {
  connectObservability,
  disconnectObservability
} from "@/lib/api/observability";
import type { components } from "@/lib/api/schema";
import { cx } from "@/lib/cx";
import { toSentence } from "@/lib/text";
import { useEscape } from "./escape";
import { CardBody, CardFoot, SettingsCard } from "./layout";
import { dateOf, day } from "./time";

type Observability = components["schemas"]["Observability"];

// ConnectionBadge says how history stands: off, connected, or connected
// but not answering.
const ConnectionBadge = ({ o }: { o: Observability }) => {
  if (!o.connected) {
    return (
      <Badge>
        <Icon name="off" />
        Not connected
      </Badge>
    );
  }
  if (!o.ready) {
    return (
      <Badge tone="warn">
        <Icon name="warn" />
        Not answering
      </Badge>
    );
  }
  return (
    <Badge tone="ok">
      <Icon name="check" />
      Connected
    </Badge>
  );
};

// The API's answer when Change keeps the saved password but the URL points
// at another host (server/internal/api/observability.go).
const NEW_PASSWORD = "Enter the password for the new URL.";

// hostOf is a URL's host and port, as the status card shows it.
const hostOf = (url: string | null): string => {
  if (!url) return "—";
  try {
    return new URL(url).host;
  } catch {
    return url;
  }
};

// ClickHouse's own refusal arrives as "clickhouse: status 403: Code: 516.
// DB::Exception: … (version 25.8.33.6 (official build))". The form shows
// what ClickHouse said, without Meridian's prefix or the version.
const clickhouseSaid = (message: string): string | null => {
  const match = message.match(/^clickhouse: (?:status \d+: )?([\s\S]*)$/);
  if (!match?.[1]) return null;
  return match[1].replace(/\s*\(version [^()]*(?:\([^()]*\))?\)\s*$/, "");
};

// A failed connect names the password when ClickHouse refused the login.
const aboutPassword = (message: string): boolean => {
  return (
    message === NEW_PASSWORD ||
    /AUTHENTICATION_FAILED|Authentication failed/.test(message)
  );
};

const ConnectError = ({ messages }: { messages: string[] }) => {
  return (
    <AlertBox tone="bad" title="Couldn't connect. Nothing was saved.">
      {messages.map((message) => {
        const said = clickhouseSaid(message);
        return said ? (
          <div key={message} className="flex flex-col gap-1">
            <span className="text-xs text-ink">ClickHouse answered:</span>
            <span className="font-mono text-xs wrap-anywhere">{said}</span>
          </div>
        ) : (
          <span key={message} className="font-mono text-xs wrap-anywhere">
            {message}
          </span>
        );
      })}
    </AlertBox>
  );
};

const formFields = new Set([
  "url",
  "user",
  "password",
  "database",
  "connection"
]);

// The non-secret half of a connection: what the mutation may keep.
type Login = { url: string; user: string; database: string };

// Keeps password managers from offering this site's sign-in, or a new
// password, for a login that belongs to ClickHouse.
const noManager = {
  "data-1p-ignore": "",
  "data-lpignore": "true",
  "data-bwignore": ""
} as const;

// ConnectForm connects ClickHouse, or with changing, switches to another
// one: the form opens with the saved URL, user and database, and a blank
// password keeps the saved one while the host stays the same. The password
// is never shown. It never rides in the mutation's variables (React Query
// keeps those after the submit): run reads it from the input and empties
// the input once the answer is in, success or not.
export const ConnectForm = ({
  o,
  changing,
  onCancel,
  onDone
}: {
  o: Observability;
  changing: boolean;
  onCancel: () => void;
  onDone: () => void;
}) => {
  const password = useRef<HTMLInputElement>(null);
  const connect = useAction({
    run: async (login: Login) => {
      const input = password.current;
      try {
        return await connectObservability({
          ...login,
          password: input?.value ?? ""
        });
      } finally {
        if (input) input.value = "";
      }
    },
    done: () => ({
      notice: changing
        ? "Connection changed. Meridian checked it and is collecting."
        : "Connected to ClickHouse. Meridian is collecting."
    })
  });
  const state = problemsOf(connect.error);
  const connection = state.errors?.connection ?? [];
  const passwordNote = connection.filter((m) => m === NEW_PASSWORD);
  const refused = connection.filter((m) => m !== NEW_PASSWORD);
  const passwordInvalid =
    connection.some(aboutPassword) || Boolean(state.errors?.password);
  const others = Object.entries(state.errors ?? {}).filter(
    ([name]) => !formFields.has(name)
  );
  const errors = {
    ...state.errors,
    password: [...(state.errors?.password ?? []), ...passwordNote]
  };

  return (
    <SettingsCard
      id="connect"
      title={
        <>
          <Icon name="database" className="text-ink-muted" />
          {changing ? "Change ClickHouse" : "Connect ClickHouse"}
        </>
      }
      end={!changing && <ConnectionBadge o={o} />}
    >
      {/* POST, so a submit before the page is ready never puts the
          password in the address. */}
      <form
        method="post"
        autoComplete="off"
        onSubmit={onSubmit((fields) =>
          connect.mutate(
            {
              url: field(fields, "url").trim(),
              user: field(fields, "user").trim(),
              database: field(fields, "database").trim()
            },
            { onSuccess: onDone }
          )
        )}
      >
        <CardBody>
          {!changing && (
            <p>
              Connecting stores metrics, runtime logs, build logs and HTTP
              requests. Events are kept {o.event_days} days and metrics{" "}
              {o.metrics_days} days; you can change both later. Until then, live
              logs, stats and traffic work as they do now.
            </p>
          )}
          {refused.length > 0 && <ConnectError messages={refused} />}
          {(state.error || others.length > 0) && (
            <AlertBox tone="bad" title="Couldn't connect. Nothing was saved.">
              {state.error && <p>{state.error}</p>}
              {others.map(([name, messages]) => (
                <p key={name}>
                  {name} {toSentence(messages)}
                </p>
              ))}
            </AlertBox>
          )}
          <div className="grid grid-cols-[repeat(auto-fit,minmax(260px,1fr))] gap-3">
            <Field
              label="URL"
              hint="ClickHouse's HTTP interface, with its port."
              name="url"
              errors={errors}
              className="col-span-full"
            >
              <input
                type="url"
                name="url"
                id="url"
                required
                className="max-w-none font-mono"
                placeholder="https://abc.clickhouse.cloud:8443"
                {...noManager}
                autoComplete="off"
                spellCheck={false}
                aria-invalid={state.errors?.url ? true : undefined}
                defaultValue={changing ? (o.url ?? "") : ""}
              />
            </Field>
            <Field
              label="User"
              hint="One login, used only by Meridian."
              name="user"
              errors={errors}
            >
              <input
                type="text"
                name="user"
                id="user"
                className="font-mono"
                placeholder="default"
                {...noManager}
                autoComplete="off"
                spellCheck={false}
                aria-invalid={state.errors?.user ? true : undefined}
                defaultValue={changing ? (o.user ?? "") : ""}
              />
            </Field>
            <Field
              label="Password"
              hint="Sealed in Meridian's vault."
              name="password"
              errors={errors}
            >
              <input
                ref={password}
                type="password"
                name="password"
                id="password"
                {...noManager}
                placeholder={
                  changing ? "Saved; leave empty to keep it" : "Password"
                }
                autoComplete="new-password"
                aria-invalid={passwordInvalid || undefined}
                className={cx(passwordInvalid && "border-bad-line")}
              />
            </Field>
            <Field
              label="Database"
              hint="Created if it doesn't exist. Meridian adds its tables here."
              name="database"
              errors={errors}
            >
              <input
                type="text"
                name="database"
                id="database"
                className="font-mono"
                placeholder="meridian"
                autoComplete="off"
                spellCheck={false}
                aria-invalid={state.errors?.database ? true : undefined}
                defaultValue={
                  changing ? (o.database ?? "meridian") : "meridian"
                }
              />
            </Field>
          </div>
        </CardBody>
        <CardFoot>
          <Button
            type="submit"
            variant="primary"
            size="small"
            disabled={connect.isPending}
          >
            {connect.isPending && (
              <Icon name="spinner" className="motion-safe:animate-spin" />
            )}
            {changing ? "Connect and switch" : "Connect"}
          </Button>
          {changing && (
            <Button
              type="button"
              variant="plain"
              size="small"
              onClick={onCancel}
            >
              Cancel
            </Button>
          )}
          <span>
            Meridian checks the login, creates the database and tables, then
            starts collecting. If a step fails, nothing is saved.
          </span>
        </CardFoot>
      </form>
    </SettingsCard>
  );
};

// DisconnectConfirm asks before Disconnect forgets the login. Escape or
// Cancel closes it.
const DisconnectConfirm = ({ onCancel }: { onCancel: () => void }) => {
  const confirm = useRef<HTMLButtonElement>(null);
  useEscape(onCancel);
  useEffect(() => confirm.current?.focus(), []);
  const disconnect = useAction({
    run: disconnectObservability,
    done: () => ({
      notice: "Disconnected. What's stored stays in your ClickHouse."
    }),
    alert: true
  });
  return (
    <div className="px-4 pb-4">
      <div
        className="flex items-start gap-2.5 rounded-tile border border-warn-line bg-warn-soft px-3.5 py-3"
        role="alertdialog"
        aria-label="Disconnect ClickHouse"
        aria-describedby="disconnect-q"
      >
        <Icon name="warn" className="mt-0.5 text-warn" />
        <div className="flex min-w-0 flex-1 flex-col gap-2.5">
          <span id="disconnect-q">
            Stop collecting and forget the login? What&apos;s stored stays in
            your ClickHouse, and history is off until you connect again.
          </span>
          <div className="flex flex-wrap gap-2">
            <Button
              ref={confirm}
              type="button"
              size="small"
              disabled={disconnect.isPending}
              onClick={() => disconnect.mutate()}
            >
              Disconnect
            </Button>
            <Button
              type="button"
              variant="plain"
              size="small"
              onClick={onCancel}
            >
              Cancel
            </Button>
          </div>
        </div>
      </div>
    </div>
  );
};

// ConnectionCard is the connected ClickHouse: whether it answers, its
// version, where it is and who Meridian signs in as, with Change and
// Disconnect.
export const ConnectionCard = ({
  o,
  changing,
  onChange
}: {
  o: Observability;
  changing: boolean;
  onChange: () => void;
}) => {
  const [asking, setAsking] = useState(false);
  const opener = useRef<HTMLButtonElement>(null);
  const since = dateOf(o.connected_at);
  return (
    <SettingsCard
      id="clickhouse"
      title={
        <>
          <Icon name="database" className="text-ink-muted" />
          ClickHouse
          <ConnectionBadge o={o} />
        </>
      }
      end={
        <span className="inline-flex gap-2">
          <Button
            type="button"
            size="small"
            aria-expanded={changing}
            aria-controls="connect"
            onClick={onChange}
          >
            Change
          </Button>
          <Button
            ref={opener}
            type="button"
            size="small"
            aria-expanded={asking}
            onClick={() => setAsking(true)}
          >
            Disconnect
          </Button>
        </span>
      }
    >
      <CardBody>
        <Facts>
          <dt>Health</dt>
          <dd className="inline-flex items-center gap-2">
            <span
              className={cx(
                "size-2 rounded-full",
                o.ready ? "bg-ok" : "bg-warn"
              )}
              aria-hidden="true"
            />
            {o.ready ? "Answering" : "Not answering. Retrying."}
          </dd>
          <dt>Version</dt>
          <dd className="font-mono">{o.version || "—"}</dd>
          <dt>Host</dt>
          <dd className="font-mono">{hostOf(o.url)}</dd>
          <dt>Database</dt>
          <dd className="font-mono">{o.database ?? "—"}</dd>
          <dt>Login</dt>
          <dd>
            <span className="font-mono">{o.user || "default"}</span>{" "}
            <span className="text-ink-muted">
              · used only by Meridian; agents send to Meridian
            </span>
          </dd>
          <dt>Connected</dt>
          <dd>{since ? day(since) : "—"}</dd>
        </Facts>
      </CardBody>
      <Reveal show={asking}>
        <DisconnectConfirm
          onCancel={() => {
            setAsking(false);
            opener.current?.focus();
          }}
        />
      </Reveal>
      <CardFoot>
        Change runs the same checks against the new ClickHouse. Disconnect stops
        collection and forgets the login; the data stays in your ClickHouse.
      </CardFoot>
    </SettingsCard>
  );
};
