import { useQuery } from "@tanstack/react-query";
import { useState } from "react";
import { Flag } from "@/components/flag";
import { countryOf } from "@/components/fleet";
import { FieldErrors } from "@/components/form-errors";
import { Badge } from "@/components/page";
import { PendingPart } from "@/components/pending";
import { Alert } from "@/components/ui/alert";
import { Button } from "@/components/ui/button";
import { Card, CardBody, CardFooter, CardHeader } from "@/components/ui/card";
import { Check } from "@/components/ui/field";
import { StatusDot } from "@/components/ui/status";
import { onSubmit, problemsOf, useAction } from "@/lib/api/action";
import { queries } from "@/lib/api/queries";
import type { RegionInfo, ServerSummary } from "@/lib/api/types";
import { cx } from "@/lib/cx";
import { useCan } from "@/lib/role";
import { setServiceNodes } from "../../../changes";

type Group = {
  code: string;
  region?: RegionInfo;
  servers: ServerSummary[];
};

// By region code, servers with no region last; servers by name within each.
const groups = (servers: ServerSummary[], regions: RegionInfo[]): Group[] => {
  const by = new Map<string, ServerSummary[]>();
  for (const s of servers) {
    const code = s.region ?? "";
    by.set(code, [...(by.get(code) ?? []), s]);
  }
  return [...by.entries()]
    .map(([code, list]) => ({
      code,
      region: regions.find((r) => r.code === code),
      servers: list.sort((a, b) => a.name.localeCompare(b.name))
    }))
    .sort((a, b) =>
      a.code === "" ? 1 : b.code === "" ? -1 : a.code.localeCompare(b.code)
    );
};

const ServerRow = ({
  server,
  picked,
  hasVolume,
  canPick,
  onPick
}: {
  server: ServerSummary;
  picked: boolean;
  hasVolume: boolean;
  canPick: boolean;
  onPick: (on: boolean) => void;
}) => {
  const country = countryOf(server);
  return (
    <Check align="center">
      <input
        type={hasVolume ? "radio" : "checkbox"}
        name="node"
        value={server.id}
        checked={picked}
        disabled={!canPick}
        onChange={(e) => onPick(e.currentTarget.checked)}
      />
      <span
        className={cx(
          "inline-flex min-w-0 items-center gap-2",
          !canPick && "text-ink-subtle"
        )}
      >
        {country && <Flag code={country} />}
        <span className="font-mono">{server.name}</span>
        {server.stale ? (
          <StatusDot tone="warn" label="Silent" />
        ) : (
          <StatusDot tone="ok" label="Reporting" />
        )}
        {server.stale && <span className="text-xs">silent</span>}
      </span>
    </Check>
  );
};

const Picker = ({
  servers,
  regions,
  shown,
  hasVolume
}: {
  servers: ServerSummary[];
  regions: RegionInfo[];
  shown: string[];
  hasVolume: boolean;
}) => {
  const [picked, setPicked] = useState<ReadonlySet<string>>(
    () => new Set(shown)
  );
  const pick = (id: string, on: boolean) => {
    if (hasVolume) return setPicked(new Set([id]));
    const next = new Set(picked);
    if (on) next.add(id);
    else next.delete(id);
    setPicked(next);
  };
  if (servers.length === 0) {
    return <p className="text-sm text-ink-muted">No servers yet.</p>;
  }
  return groups(servers, regions).map((g) => {
    const count = g.servers.filter((s) => picked.has(s.id)).length;
    return (
      <fieldset key={g.code} className="flex flex-col gap-2">
        <legend className="flex w-full items-center justify-between gap-3 pb-2 text-sm">
          <span className="inline-flex items-center gap-2 font-medium">
            {g.region && <Flag code={g.region.country} />}
            {g.code === "" ? (
              "No region"
            ) : (
              <>
                <span className="font-mono">{g.code}</span>
                {g.region && (
                  <span className="font-normal text-ink-muted">
                    {g.region.city}
                  </span>
                )}
              </>
            )}
          </span>
          <span className="text-xs text-ink-muted">
            {count} of {g.servers.length}
          </span>
        </legend>
        <div className="flex flex-col gap-2 pl-6">
          {g.servers.map((s) => (
            <ServerRow
              key={s.id}
              server={s}
              picked={picked.has(s.id)}
              hasVolume={hasVolume}
              // A silent server takes no new copy; one it runs on can stay.
              canPick={!s.stale || shown.includes(s.id)}
              onPick={(on) => pick(s.id, on)}
            />
          ))}
        </div>
      </fieldset>
    );
  });
};

export const NodesCard = ({
  id,
  nodeIds,
  draftNodeIds,
  hasVolume
}: {
  id: string;
  nodeIds: string[];
  draftNodeIds: string[] | null;
  hasVolume: boolean;
}) => {
  const writes = useCan("member");
  const servers = useQuery(queries.servers());
  const regions = useQuery(queries.regions());
  const save = useAction({
    run: (form: FormData) => setServiceNodes(id, form),
    done: () => ({ notice: "Staged. Deploy the changes to apply them." })
  });
  const { error, errors } = problemsOf(save.error);
  const shown = draftNodeIds ?? nodeIds;
  return (
    <Card as="section" id="nodes" aria-labelledby="h-nodes" className="min-w-0">
      <CardHeader id="h-nodes" title="Servers">
        {draftNodeIds && <Badge tone="info">Staged</Badge>}
      </CardHeader>
      <form onSubmit={onSubmit((fields) => save.mutate(fields))}>
        <fieldset disabled={!writes} className="contents">
          <CardBody>
            {error && (
              <Alert tone="bad">
                <p>{error}</p>
              </Alert>
            )}
            <div className="flex flex-col gap-5">
              {servers.data && regions.data ? (
                // Keyed so the ticks start over when what is stored changes.
                <Picker
                  key={shown.join()}
                  servers={servers.data.servers.filter((s) => s.live_node)}
                  regions={regions.data}
                  shown={shown}
                  hasVolume={hasVolume}
                />
              ) : (
                <PendingPart queries={[servers, regions]} what="the servers" />
              )}
              <FieldErrors errors={errors} name="node_ids" />
            </div>
          </CardBody>
          <CardFooter
            action={
              writes ? (
                <Button
                  type="submit"
                  variant="primary"
                  size="small"
                  disabled={save.isPending}
                >
                  Save
                </Button>
              ) : undefined
            }
          >
            <span>
              {shown.length === 0
                ? "Meridian picks one on its first deploy. "
                : "Deploys with the other staged changes. "}
              {hasVolume
                ? "With a volume it runs on one server: its data moves there."
                : "It runs a copy on each server ticked; the old ones serve until the new ones are healthy."}
            </span>
          </CardFooter>
        </fieldset>
      </form>
    </Card>
  );
};
