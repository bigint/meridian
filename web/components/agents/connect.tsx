"use client";

import Link from "next/link";
import { createToken } from "@/app/(shell)/agents/changes";
import { CodeBlock } from "@/components/code-block";
import { FieldErrors } from "@/components/form-errors";
import { Icon } from "@/components/icon";
import { AlertBox } from "@/components/page";
import { Button } from "@/components/ui/button";
import { Field } from "@/components/ui/field";
import { Modal } from "@/components/ui/modal";
import { onSubmit, problemsOf, useAction } from "@/lib/api/action";
import { cx } from "@/lib/cx";
import type { Token } from "./fleet";

const kinds = [
  {
    value: "server",
    title: "One server",
    text: "Bound to the first server that uses it"
  },
  { value: "fleet", title: "Fleet", text: "Any new server can join with it" }
] as const;

// One numbered step of connecting.
const Step = ({ n, children }: { n: number; children: React.ReactNode }) => {
  return (
    <li className="flex gap-3">
      <span
        className="mt-px grid size-5 shrink-0 place-items-center rounded-full bg-raised text-xs text-ink-muted"
        aria-hidden="true"
      >
        {n}
      </span>
      <div className="flex min-w-0 flex-1 flex-col gap-3">{children}</div>
    </li>
  );
};

// Make a token, run the agent with it, and see it report. What it makes
// lives only while the panel is open: the token is shown once.
const Steps = ({ install, tokens }: { install: string; tokens: Token[] }) => {
  const create = useAction({ run: createToken });
  const { error, errors } = problemsOf(create.error);
  const made = create.data;
  const token = made && tokens.find((t) => t.id === made.id);
  const command = made ? install.replace("<token>", made.token) : install;
  return (
    <ol className="flex flex-col gap-6">
      <Step n={1}>
        {made ? (
          <AlertBox tone="warn" title="Copy this token now">
            <p>Meridian keeps only a digest and can&apos;t show it again.</p>
            <CodeBlock code={made.token} label="MERIDIAN_TOKEN" />
          </AlertBox>
        ) : (
          <form
            onSubmit={onSubmit((fields) => create.mutate(fields))}
            className="flex flex-col gap-3"
          >
            <Field label="Token label" name="label" errors={errors}>
              <input
                type="text"
                id="label"
                name="label"
                required
                placeholder="hel-1 or ci-runners"
                data-autofocus
              />
            </Field>
            <fieldset className="grid grid-cols-2 gap-2">
              <legend className="sr-only">Who can use it</legend>
              {kinds.map((kind) => (
                <label
                  key={kind.value}
                  className={cx(
                    "flex cursor-pointer flex-col gap-0.5 rounded-md border border-line p-2.5 text-xs text-ink-muted hover:border-line-strong",
                    "has-checked:border-accent has-checked:bg-accent-soft has-focus-visible:outline-2 has-focus-visible:outline-accent"
                  )}
                >
                  <input
                    type="radio"
                    name="kind"
                    value={kind.value}
                    defaultChecked={kind.value === "server"}
                    className="sr-only"
                  />
                  <span className="text-sm font-medium text-ink">
                    {kind.title}
                  </span>
                  {kind.text}
                </label>
              ))}
            </fieldset>
            {error && <FieldErrors errors={{ error: [error] }} name="error" />}
            <Button
              type="submit"
              variant="primary"
              className="self-start"
              disabled={create.isPending}
            >
              {create.isPending && (
                <Icon name="spinner" className="motion-safe:animate-spin" />
              )}
              Create token
            </Button>
          </form>
        )}
      </Step>
      <Step n={2}>
        <p className="text-ink-muted">
          Run this on the host. The agent only connects out to Meridian, and
          reads Docker through its socket, read-only.
        </p>
        <CodeBlock code={command} label="shell" />
      </Step>
      <Step n={3}>
        {!made ? (
          <p className="text-ink-faint">
            Once it runs, the agent reports here.
          </p>
        ) : token?.server ? (
          <p className="flex items-center gap-2 text-ok">
            <Icon name="in_sync" className="size-4" />
            <span>
              Connected:{" "}
              <Link
                href={`/servers/${token.server.id}`}
                className="font-mono text-xs"
              >
                {token.server.name}
              </Link>{" "}
              reports with it.
            </span>
          </p>
        ) : token?.last_used_at ? (
          <p className="flex items-center gap-2 text-ok">
            <Icon name="in_sync" className="size-4" />
            An agent has signed in with it.
          </p>
        ) : (
          <p className="flex items-center gap-2 text-ink-muted">
            <Icon name="spinner" className="size-4 motion-safe:animate-spin" />
            Waiting for the first report…
          </p>
        )}
      </Step>
    </ol>
  );
};

// The side panel that connects an agent run by hand on another Docker host.
export const ConnectAgent = ({
  open,
  onClose,
  install,
  tokens
}: {
  open: boolean;
  onClose: () => void;
  install: string;
  tokens: Token[];
}) => {
  return (
    <Modal
      side
      open={open}
      onClose={onClose}
      title="Connect an agent"
      description={
        <>
          For a Docker host that should report its containers without joining
          the fleet. To add a full server, use{" "}
          <Link href="/servers/add">Servers, Add server</Link> instead.
        </>
      }
    >
      <Steps install={install} tokens={tokens} />
    </Modal>
  );
};
