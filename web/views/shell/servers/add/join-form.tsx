import { useMutation, useQuery } from "@tanstack/react-query";
import { useEffect, useRef, useState } from "react";
import { useCrumbs } from "@/components/crumbs";
import { Alert } from "@/components/ui/alert";
import { Button } from "@/components/ui/button";
import { Card } from "@/components/ui/card";
import { announce } from "@/lib/announce";
import { onSubmit, problemsOf } from "@/lib/api/action";
import { queries } from "@/lib/api/queries";
import type { components } from "@/lib/api/schema";
import { useRouter } from "@/lib/navigation";
import { clockUtc } from "@/lib/time";
import { createJoinCommand } from "../changes";
import { FleetAside } from "./fleet-aside";
import { JoinCommand } from "./join-command";
import { RoleChoices } from "./role-choices";
import { Step } from "./step";

type Server = components["schemas"]["ServerSummary"];

const useWaited = (made: { at: Date } | null) => {
  const [waited, setWaited] = useState(0);
  useEffect(() => {
    if (!made) return;
    const timer = setInterval(
      () => setWaited(Math.round((Date.now() - made.at.getTime()) / 1000)),
      1000
    );
    return () => clearInterval(timer);
  }, [made]);
  return waited;
};

// The command lives only in this page's memory, never in the query cache.
export const JoinForm = () => {
  useCrumbs([{ label: "Servers", href: "/servers" }, { label: "Add server" }]);
  const router = useRouter();
  const [made, setMade] = useState<{ at: Date; roles: string[] } | null>(null);
  const known = useRef<Set<string> | null>(null);
  const newcomer = (list: Server[] | undefined) =>
    known.current ? list?.find((s) => !known.current?.has(s.id)) : undefined;
  const servers = useQuery({
    ...queries.servers(),
    refetchInterval: (query) =>
      made && !newcomer(query.state.data?.servers) ? 3000 : false
  });
  const create = useMutation({
    mutationFn: createJoinCommand,
    onSuccess: (_, form) => {
      known.current = new Set(servers.data?.servers.map((s) => s.id));
      setMade({ at: new Date(), roles: form.getAll("role").map(String) });
      announce("Join command made. Run it on the server as root.");
    }
  });
  const { error, errors } = problemsOf(create.error);

  // Open the new server once, however often the list is read again.
  const arrived = newcomer(servers.data?.servers);
  const opened = useRef(false);
  useEffect(() => {
    if (!arrived || opened.current) return;
    opened.current = true;
    announce(`${arrived.name} joined.`);
    router.push(`/servers/${arrived.id}`);
  }, [arrived, router]);

  const waited = useWaited(made);

  const list = servers.data?.servers ?? [];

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
            <RoleChoices errors={errors} />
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
                  Made at {clockUtc(made.at)} for {made.roles.join(", ")}.
                </span>
              )}
            </div>
            {error && (
              <Alert tone="bad">
                <p>{error}</p>
              </Alert>
            )}
            {servers.error && !servers.data && (
              <Alert tone="bad">
                <p>
                  Meridian couldn&apos;t read the server list, so it can&apos;t
                  watch for the new server. Reload the page to try again.
                </p>
              </Alert>
            )}
          </Step>
        </form>

        <Step n={3} title="Run it on the server" last>
          {create.data ? (
            <JoinCommand join={create.data} waited={waited} />
          ) : (
            <p className="text-xs text-ink-muted">
              The command shows here once you make it.
            </p>
          )}
        </Step>
      </Card>

      <FleetAside list={list} />
    </div>
  );
};
