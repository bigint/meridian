import { useQuery } from "@tanstack/react-query";
import { Fragment } from "react";
import { Icon } from "@/components/icon";
import { Link } from "@/components/link";
import { Card, CardBody, CardHeader } from "@/components/ui/card";
import { Facts } from "@/components/ui/facts";
import { queries } from "@/lib/api/queries";
import type { components } from "@/lib/api/schema";
import { formatNumber } from "@/lib/text";

type Server = components["schemas"]["ServerSummary"];

// A version run by a few servers names them, so the odd ones out are a
// click away; past this many it only counts them.
const NAMED = 3;

// Agents says which agent versions the servers run, the most common first:
// "5 on 0.9.2 · 1 on 0.8.7 (sgp-1)".
const Agents = ({ servers }: { servers: Server[] }) => {
  const byVersion = new Map<string, Server[]>();
  for (const s of servers) {
    const v = s.agent_version ?? "";
    byVersion.set(v, [...(byVersion.get(v) ?? []), s]);
  }
  const groups = [...byVersion.entries()].sort(
    (a, b) => b[1].length - a[1].length || a[0].localeCompare(b[0])
  );
  if (groups.length === 0) {
    return <span className="text-ink-muted">No servers yet</span>;
  }
  return (
    <>
      {groups.map(([version, list], i) => (
        <Fragment key={version}>
          {i > 0 && " · "}
          {formatNumber(list.length)}{" "}
          {version ? "on " : "with no version reported"}
          {version && <span className="font-mono">{version}</span>}
          {i > 0 && list.length <= NAMED && (
            <>
              {" ("}
              {list.map((s, j) => (
                <Fragment key={s.id}>
                  {j > 0 && ", "}
                  <Link href={`/servers/${s.id}`} className="hover:underline">
                    {s.name}
                  </Link>
                </Fragment>
              ))}
              {")"}
            </>
          )}
        </Fragment>
      ))}
    </>
  );
};

// AboutCard says which Meridian this is and what its agents run.
export const AboutCard = ({ version }: { version: string }) => {
  const servers = useQuery(queries.servers());
  return (
    <Card as="section" id="about" aria-labelledby="h-about" className="min-w-0">
      <CardHeader id="h-about" title="About" />
      <CardBody>
        <Facts>
          <dt>Version</dt>
          <dd className="font-mono">{version}</dd>
          <dt>Agents</dt>
          <dd>
            {servers.data ? (
              <Agents servers={servers.data.servers} />
            ) : servers.error ? (
              <span className="text-bad">Couldn&apos;t load servers</span>
            ) : (
              <span role="status">
                <Icon
                  name="spinner"
                  className="size-3.5 text-ink-subtle motion-safe:animate-spin"
                />
                <span className="sr-only">Loading…</span>
              </span>
            )}
          </dd>
        </Facts>
      </CardBody>
    </Card>
  );
};
