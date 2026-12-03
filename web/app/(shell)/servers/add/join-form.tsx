"use client";

import { useMutation, useQuery } from "@tanstack/react-query";
import Link from "next/link";
import { useRouter } from "next/navigation";
import { useEffect, useRef, useState } from "react";
import { CodeBlock } from "@/components/code-block";
import { useCrumbs } from "@/components/crumbs";
import { Icon } from "@/components/icon";
import { AlertBox, Badge } from "@/components/page";
import { Dot } from "@/components/servers/dot";
import { Button } from "@/components/ui/button";
import { Card, CardHeader } from "@/components/ui/card";
import { Field } from "@/components/ui/field";
import { onSubmit, problemsOf } from "@/lib/api/action";
import { queries } from "@/lib/api/queries";
import { createJoinLine } from "../changes";

const roles = [
  {
    value: "node",
    name: "Node",
    detail: "Runs your services' containers."
  },
  {
    value: "builder",
    name: "Builder",
    detail: "Builds your repositories into images with Railpack."
  },
  {
    value: "control",
    name: "Control",
    detail: "Runs Meridian itself. Only the first server needs it."
  }
] as const;

const clock = (date: Date) =>
  date.toLocaleTimeString([], { hour: "2-digit", minute: "2-digit" });

// JoinForm makes a join line, shown once: it lives only in this page's
// memory, never in the query cache. Once it is made, the page watches for
// the new server and opens it when its agent checks in.
export function JoinForm() {
  useCrumbs([{ label: "Servers", href: "/servers" }, { label: "Add server" }]);
  const router = useRouter();
  const [made, setMade] = useState<{ at: Date; roles: string[] } | null>(null);
  const servers = useQuery({
    ...queries.servers({}),
    // Watching for the new server starts with the command.
    refetchInterval: made ? 3000 : false
  });
  // The servers there were when the command was made.
  const known = useRef<Set<number> | null>(null);
  const create = useMutation({
    mutationFn: createJoinLine,
    onSuccess: (_, form) => {
      known.current = new Set(servers.data?.servers.map((s) => s.id));
      setMade({ at: new Date(), roles: form.getAll("role").map(String) });
    }
  });
  const { error, errors } = problemsOf(create.error);

  const arrived = known.current
    ? servers.data?.servers.find((s) => !known.current?.has(s.id))
    : undefined;
  useEffect(() => {
    if (arrived) router.push(`/servers/${arrived.id}`);
  }, [arrived, router]);

  // Seconds since the command was made.
  const [waited, setWaited] = useState(0);
  useEffect(() => {
    if (!made) return;
    const timer = setInterval(
      () => setWaited(Math.round((Date.now() - made.at.getTime()) / 1000)),
      1000
    );
    return () => clearInterval(timer);
  }, [made]);

  const list = servers.data?.servers ?? [];
  const reporting = list.filter((s) => s.reporting && !s.stale);
  const silent = list.filter((s) => s.stale);

  return (
    <div className="flex flex-wrap items-start gap-4">
      <Card
        as="section"
        className="min-w-0 grow-999 basis-140"
        aria-label="Join a server"
      >
        <form
          onSubmit={onSubmit((fields) => create.mutate(fields))}
          className="contents"
        >
          <Step n={1} title="Choose roles" last={false}>
            <p className="text-xs text-ink-muted">What this server is for.</p>
            <Field label="Roles" name="roles" as="fieldset" errors={errors}>
              <div className="grid grid-cols-[repeat(auto-fit,minmax(190px,1fr))] gap-2.5">
                {roles.map((role) => (
                  <label
                    key={role.value}
                    className="flex cursor-pointer gap-2.5 rounded-lg border border-line px-3.5 py-3 has-checked:border-accent/50 has-checked:bg-accent-soft"
                  >
                    <input
                      type="checkbox"
                      name="role"
                      value={role.value}
                      defaultChecked={role.value === "node"}
                      className="mt-1"
                    />
                    <span className="flex flex-col gap-0.5">
                      <span className="font-medium">{role.name}</span>
                      <span className="text-xs text-ink-muted">
                        {role.detail}
                      </span>
                    </span>
                  </label>
                ))}
              </div>
            </Field>
          </Step>

          <Step n={2} title="Make the join command" last={false}>
            <p className="text-xs text-ink-muted">
              The command carries a one-time token for the roles above.
            </p>
            <div className="flex flex-wrap items-center gap-2.5">
              <Button
                type="submit"
                variant="primary"
                disabled={create.isPending || !servers.data}
              >
                {made ? "Make a new command" : "Make join command"}
              </Button>
              {made && (
                <span className="text-xs text-ink-muted">
                  Made at {clock(made.at)} for {made.roles.join(", ")}.
                </span>
              )}
            </div>
            {error && (
              <AlertBox tone="bad">
                <p>{error}</p>
              </AlertBox>
            )}
            {servers.error && !servers.data && (
              <AlertBox tone="bad">
                <p>
                  Meridian couldn&apos;t read the server list, so it can&apos;t
                  watch for the new server. Reload the page to try again.
                </p>
              </AlertBox>
            )}
          </Step>
        </form>

        <Step n={3} title="Run it on the server" last>
          {create.data ? (
            <>
              <p className="text-xs text-ink-muted">As root.</p>
              <CodeBlock code={create.data.command} label="Join command" />
              <AlertBox
                tone="warn"
                title={`Works once, for an hour (until ${clock(new Date(create.data.expires_at))}).`}
              >
                <p>
                  Meridian can&apos;t show it again. After that, make a new
                  command. Anyone with it can join a server, so share it only
                  over a channel you trust.
                </p>
              </AlertBox>
              <div className="flex items-center gap-3 rounded-lg border border-line bg-surface px-3.5 py-3">
                <span
                  className="size-2 shrink-0 rounded-full bg-info"
                  aria-hidden="true"
                />
                <div className="min-w-0 flex-1" role="status">
                  <div className="font-medium">
                    Waiting for the server to report…
                  </div>
                  <div className="text-xs text-ink-muted">
                    This page moves to the new server as soon as its agent
                    checks in.
                  </div>
                </div>
                <span
                  className="font-mono text-xs text-ink-muted"
                  aria-hidden="true"
                >
                  waiting {Math.floor(waited / 60)}:
                  {String(waited % 60).padStart(2, "0")}
                </span>
              </div>
            </>
          ) : (
            <p className="text-xs text-ink-muted">
              The command shows here once you make it.
            </p>
          )}
        </Step>
      </Card>

      <aside
        className="flex min-w-0 grow basis-75 flex-col gap-4"
        aria-label="Fleet"
      >
        <Card>
          <CardHeader>
            <span>Fleet today</span>
            <Link href="/servers" className="text-xs font-normal">
              All servers
            </Link>
          </CardHeader>
          <ul>
            <FleetRow tone="ok" label={`${reporting.length} reporting`}>
              {reporting.map((s) => s.short_name).join(", ")}
            </FleetRow>
            <FleetRow tone="warn" label={`${silent.length} silent`}>
              {silent.map((s) => s.short_name).join(", ")}
            </FleetRow>
          </ul>
        </Card>
        {list.some((s) => s.agent_version) && (
          <Card>
            <CardHeader>Agent versions</CardHeader>
            <div className="flex flex-wrap gap-1.5 p-4">
              {[...new Set(list.map((s) => s.agent_version).filter(Boolean))]
                .sort()
                .map((v) => (
                  <Badge key={v} mono>
                    <Icon name="servers" />
                    {v}
                  </Badge>
                ))}
            </div>
          </Card>
        )}
      </aside>
    </div>
  );
}

// One numbered step of the card.
function Step({
  n,
  title,
  last,
  children
}: {
  n: number;
  title: string;
  last: boolean;
  children: React.ReactNode;
}) {
  return (
    <div
      className={`flex gap-4 px-5 pt-5 pb-6 ${last ? "" : "border-b border-line"}`}
    >
      <span
        className="grid size-8 shrink-0 place-items-center rounded-full bg-raised text-sm font-semibold"
        aria-hidden="true"
      >
        {n}
      </span>
      <div className="flex min-w-0 flex-1 flex-col gap-3">
        <h2 className="text-sm font-semibold">{title}</h2>
        {children}
      </div>
    </div>
  );
}

function FleetRow({
  tone,
  label,
  children
}: {
  tone: "ok" | "warn";
  label: string;
  children: React.ReactNode;
}) {
  return (
    <li className="flex items-center gap-3 border-b border-line px-4 py-3 last:border-b-0">
      <Dot tone={tone} />
      <span className="whitespace-nowrap">{label}</span>
      <span className="min-w-0 flex-1 truncate text-end text-xs text-ink-muted">
        {children}
      </span>
    </li>
  );
}
