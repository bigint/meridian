import { useQuery } from "@tanstack/react-query";
import { AutoRefresh } from "@/components/auto-refresh";
import { ConfirmButton } from "@/components/confirm-button";
import { useCrumbs } from "@/components/crumbs";
import { Icon } from "@/components/icon";
import { Badge } from "@/components/page";
import { Pending } from "@/components/pending";
import { SettingsTab } from "@/components/settings/layout";
import { Alert } from "@/components/ui/alert";
import { Button, buttonClass } from "@/components/ui/button";
import { Card, CardBody, CardFooter, CardHeader } from "@/components/ui/card";
import { Facts } from "@/components/ui/facts";
import { Field } from "@/components/ui/field";
import { onSubmit, problemsOf, useAction } from "@/lib/api/action";
import { ApiError } from "@/lib/api/client";
import { queries } from "@/lib/api/queries";
import type { components } from "@/lib/api/schema";
import { toSentence } from "@/lib/text";
import {
  deleteGitHubApp,
  saveGitHubWebhook,
  startGitHubApp
} from "@/views/shell/settings/changes";
import { NoSecretsKey } from "./tabs";

type GitHubApp = components["schemas"]["GitHubApp"];

const external =
  "font-medium text-accent underline decoration-ink-subtle underline-offset-2 hover:decoration-current";

// The card's title: the icon, the name, what it is for.
const Title = ({ name }: { name: string }) => {
  return (
    <>
      <span
        className="inline-flex size-8 items-center justify-center rounded-lg bg-raised"
        aria-hidden="true"
      >
        <Icon name="git_host" />
      </span>
      <span className="flex flex-col leading-tight">
        {name}
        <span className="text-xs font-normal text-ink-muted">
          Repos to build, pushes to deploy
        </span>
      </span>
    </>
  );
};

// What a form shows that none of its fields do.
const FormProblems = ({
  error,
  fields
}: {
  error: unknown;
  fields: string[];
}) => {
  const state = problemsOf(error);
  const others = Object.entries(state.errors ?? {}).filter(
    ([name]) => !fields.includes(name)
  );
  if (!state.error && others.length === 0) return null;
  return (
    <Alert tone="bad" title="Not done.">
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

// MakeApp has GitHub make Meridian's App from a manifest: the browser leaves
// for GitHub and comes back with the App made.
const MakeApp = ({
  defaultWebhookUrl,
  canKeep
}: {
  defaultWebhookUrl: string;
  canKeep: boolean;
}) => {
  const start = useAction({ run: startGitHubApp });
  const state = problemsOf(start.error);
  return (
    <Card className="flex flex-col">
      <CardHeader title={<Title name="GitHub" />}>
        <Badge tone="mute">
          <Icon name="unknown" />
          Not connected
        </Badge>
      </CardHeader>
      <form
        className="flex flex-1 flex-col"
        onSubmit={onSubmit((fields) => start.mutate(fields))}
      >
        <CardBody>
          <div className="flex flex-col gap-4">
            <p className="text-ink-muted">
              Meridian reads your repositories as a GitHub App it makes for
              itself. GitHub sends the App&apos;s pushes to the webhook address,
              so it has to reach Meridian&apos;s <code>/hooks/github</code> from
              the internet. Nothing else of Meridian&apos;s needs to.
            </p>
            <FormProblems error={start.error} fields={["webhook_url", "org"]} />
            <Field
              label="Webhook address"
              hint="Where GitHub sends pushes: Meridian's /hooks/github as the internet reaches it."
              name="webhook_url"
              errors={state.errors}
            >
              <input
                type="url"
                name="webhook_url"
                id="webhook_url"
                required
                className="max-w-none font-mono"
                defaultValue={defaultWebhookUrl}
                spellCheck={false}
              />
            </Field>
            <Field
              label="Organization"
              hint="Leave it blank to make the App on your own GitHub account."
              name="org"
              errors={state.errors}
            >
              <input
                type="text"
                name="org"
                id="org"
                className="font-mono"
                placeholder="acme"
                spellCheck={false}
              />
            </Field>
          </div>
        </CardBody>
        <CardFooter>
          <div className="flex flex-wrap items-center gap-2">
            <Button
              type="submit"
              variant="primary"
              size="small"
              disabled={!canKeep || start.isPending}
            >
              {start.isPending && (
                <Icon name="spinner" className="motion-safe:animate-spin" />
              )}
              Make the App on GitHub
            </Button>
            <span className="ms-auto">
              GitHub asks you to name it, then sends you back here.
            </span>
          </div>
        </CardFooter>
      </form>
    </Card>
  );
};

// Installations lists the accounts the App is installed on.
const Installations = () => {
  const read = useQuery(queries.githubInstallations());
  if (read.isPending) {
    return <Icon name="spinner" className="motion-safe:animate-spin" />;
  }
  if (!read.data) {
    return (
      <span className="text-bad">
        {(read.error instanceof ApiError && read.error.said) ||
          "GitHub didn't list them. Try again in a minute."}
      </span>
    );
  }
  if (read.data.installations.length === 0) {
    return (
      <span className="text-ink-muted">
        None yet: install it on the accounts whose repositories you build.
      </span>
    );
  }
  return (
    <span className="flex flex-col gap-1">
      {read.data.installations.map((it) => (
        <span key={it.account}>
          <a
            href={it.html_url}
            className={external}
            rel="noreferrer"
            target="_blank"
          >
            {it.account}
          </a>{" "}
          <span className="text-xs text-ink-muted">
            {it.all_repositories ? "every repository" : "picked repositories"}
          </span>
        </span>
      ))}
    </span>
  );
};

// WebhookForm points the App's webhook at another address.
const WebhookForm = ({ url }: { url: string }) => {
  const save = useAction({
    run: saveGitHubWebhook,
    done: () => ({ notice: "GitHub sends pushes there now." })
  });
  const state = problemsOf(save.error);
  const invalid = state.errors?.webhook_url;
  return (
    <form
      className="flex flex-col gap-1"
      onSubmit={onSubmit((fields) => save.mutate(fields))}
    >
      <span className="flex flex-wrap items-center gap-2">
        <input
          type="url"
          name="webhook_url"
          aria-label="Webhook address"
          required
          className="min-w-0 flex-[1_1_320px] font-mono"
          defaultValue={url}
          spellCheck={false}
          aria-invalid={invalid ? true : undefined}
        />
        <Button type="submit" size="small" disabled={save.isPending}>
          Save
        </Button>
      </span>
      {(invalid || state.error) && (
        <span className="text-bad">
          {invalid ? toSentence(invalid) : state.error}
        </span>
      )}
    </form>
  );
};

// AppCard is the App Meridian made: where it lives, where its pushes go, and
// the accounts it is installed on.
const AppCard = ({
  app,
  connected
}: {
  app: GitHubApp;
  connected: boolean;
}) => {
  const forget = useAction({
    run: deleteGitHubApp,
    alert: true,
    done: () => ({ notice: "GitHub App forgotten. Delete it on GitHub too." })
  });
  return (
    <Card className="flex flex-col">
      <CardHeader title={<Title name="GitHub" />}>
        {connected ? (
          <Badge tone="ok">
            <Icon name="in_sync" />
            Connected
          </Badge>
        ) : (
          <Badge tone="bad">
            <Icon name="bad" />
            Its key doesn&apos;t open
          </Badge>
        )}
      </CardHeader>
      <div className="flex-1">
        <CardBody>
          <Facts>
            <dt>App</dt>
            <dd>
              <a
                href={app.html_url}
                className={external}
                rel="noreferrer"
                target="_blank"
              >
                {app.name}
              </a>{" "}
              <span className="text-xs text-ink-muted">
                owned by {app.owner}
              </span>
            </dd>
            <dt>Key</dt>
            <dd>Sealed and never shown again</dd>
            <dt>Webhook</dt>
            <dd>
              <WebhookForm url={app.webhook_url} />
            </dd>
            <dt>Installed on</dt>
            <dd>{connected ? <Installations /> : "—"}</dd>
          </Facts>
        </CardBody>
      </div>
      <CardFooter>
        <div className="flex flex-wrap items-center gap-2">
          <a
            href={app.install_url}
            className={buttonClass("primary", "small")}
            rel="noreferrer"
            target="_blank"
          >
            Install on an account
          </a>
          <ConfirmButton
            message="Forget the GitHub App?"
            detail="Meridian can't read repositories or hear pushes until an App is made again. The App stays on GitHub: delete it there."
            variant="danger"
            size="small"
            disabled={forget.isPending}
            onConfirm={() => forget.mutate()}
          >
            Forget
          </ConfirmButton>
          <span className="ms-auto">
            Forgetting stops builds from repos; running services stay up.
          </span>
        </div>
      </CardFooter>
    </Card>
  );
};

// Settings · GitHub: the App Meridian reads your repositories as.
export const GitHubTab = () => {
  useCrumbs([
    { label: "Settings", href: "/settings" },
    { label: "GitHub", href: "/settings/github" }
  ]);
  const read = useQuery(queries.github());
  return (
    <SettingsTab title="GitHub">
      <AutoRefresh />
      {!read.data ? (
        <Pending queries={[read]} />
      ) : (
        <>
          {!read.data.can_keep && <NoSecretsKey />}
          {read.data.app ? (
            <AppCard app={read.data.app} connected={read.data.connected} />
          ) : (
            <MakeApp
              defaultWebhookUrl={read.data.default_webhook_url}
              canKeep={read.data.can_keep}
            />
          )}
        </>
      )}
    </SettingsTab>
  );
};
