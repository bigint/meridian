import { lineOf } from "@/components/charts/history";
import {
  HistoryUnavailable,
  historyCode
} from "@/components/charts/history-state";
import { hostNow } from "@/components/servers/stats";
import { Card, CardFooter, CardHeader } from "@/components/ui/card";
import { EmptyRow, Table } from "@/components/ui/table";
import type { ServerSummary } from "@/lib/api/types";
import { usePathname, useRouter, useSearchParams } from "@/lib/navigation";
import { pluralize } from "@/lib/text";
import { ServerFilters } from "./server-filters";
import { CAPPED, ServerRow } from "./server-row";
import { TOP_SERVERS, useServersNow } from "./use-fleet";

export const labelValues = (
  servers: ServerSummary[],
  key: string
): string[] => {
  return [
    ...new Set(
      servers.map((s) => s.labels[key]).filter((v): v is string => !!v)
    )
  ].sort();
};

export const regionValues = (servers: ServerSummary[]): string[] => {
  return [
    ...new Set(servers.map((s) => s.region).filter((v): v is string => !!v))
  ].sort();
};

const filterServers = (
  servers: ServerSummary[],
  {
    q,
    region,
    provider,
    role,
    silentOnly
  }: {
    q: string;
    region: string;
    provider: string;
    role: string;
    silentOnly: boolean;
  }
) => {
  return servers.filter((s) => {
    const hay = [
      s.name,
      s.hostname,
      ...Object.entries(s.labels).map(([k, v]) => `${k}=${v}`)
    ]
      .join(" ")
      .toLowerCase();
    return (
      (!q || hay.includes(q)) &&
      (!region || s.region === region) &&
      (!provider || s.labels.provider === provider) &&
      (!role || s.roles.includes(role)) &&
      (!silentOnly || s.stale)
    );
  });
};

export const ServersTable = ({
  servers,
  release,
  onIssues
}: {
  servers: ServerSummary[];
  release: string | null;
  onIssues: (id: string) => void;
}) => {
  const router = useRouter();
  const path = usePathname();
  const search = useSearchParams();
  const q = (search.get("q") ?? "").trim().toLowerCase();
  const region = search.get("region") ?? "";
  const provider = search.get("provider") ?? "";
  const role = search.get("role") ?? "";
  const silentOnly = search.get("silent") === "1";
  const now = useServersNow();

  const regions = regionValues(servers);
  const providers = labelValues(servers, "provider");
  const roles = [...new Set(servers.flatMap((s) => s.roles))].sort();
  const silent = servers.filter((s) => s.stale).length;

  const shown = filterServers(servers, {
    q,
    region,
    provider,
    role,
    silentOnly
  });

  // Filters replace the URL, so the list keeps its place and focus stays put.
  const setParam = (key: string, value: string) => {
    const next = new URLSearchParams(search.toString());
    if (value) next.set(key, value);
    else next.delete(key);
    const text = next.toString();
    router.replace(text ? `${path}?${text}` : path, { scroll: false });
  };

  // by=server keeps the 10 busiest servers; the rest have no line.
  const capped = Boolean(now.data) && servers.length > TOP_SERVERS;
  const noFigure = (id: string) =>
    capped && !lineOf(now.data, `cpu_percent:${id}`);
  const unavailable = historyCode(now.error) === "unavailable";

  return (
    <Card as="section" aria-label="All servers">
      <CardHeader>
        <ServerFilters
          query={search.get("q") ?? ""}
          region={region}
          provider={provider}
          role={role}
          silentOnly={silentOnly}
          silent={silent}
          regions={regions}
          providers={providers}
          roles={roles}
          setParam={setParam}
        />
        <span className="text-xs font-normal text-ink-muted">
          {shown.length === servers.length
            ? `Showing ${pluralize(servers.length, "server")}`
            : `Showing ${shown.length} of ${servers.length} servers`}
        </span>
      </CardHeader>
      <div className="relative overflow-x-auto">
        <Table>
          <thead>
            <tr>
              <th scope="col">Server</th>
              <th scope="col">Location</th>
              <th scope="col">Roles and labels</th>
              <th scope="col" className="text-end">
                Containers
              </th>
              <th scope="col">CPU</th>
              <th scope="col">Memory</th>
              <th scope="col">Disk</th>
              <th scope="col" className="text-end">
                Load, 1 min
              </th>
              <th scope="col">Agent</th>
            </tr>
          </thead>
          <tbody>
            {shown.map((s) => (
              <ServerRow
                key={s.id}
                server={s}
                host={hostNow(now.data, s.id)}
                release={release}
                capped={noFigure(s.id)}
                onIssues={() => onIssues(s.id)}
              />
            ))}
            {shown.length === 0 && (
              <EmptyRow columns={9}>
                {servers.length === 0
                  ? "No servers."
                  : "No servers match these filters."}
              </EmptyRow>
            )}
          </tbody>
        </Table>
      </div>
      {(capped || silent > 0 || unavailable) && (
        <CardFooter>
          {capped && `A dash means ${CAPPED.toLowerCase()}. `}
          {silent > 0 &&
            "Silent rows show the last figures before the server went quiet."}
          {unavailable && <HistoryUnavailable />}
        </CardFooter>
      )}
    </Card>
  );
};
