import { useTypedFilter } from "@/components/board/filters";
import { formatValue } from "@/components/charts/format";
import { lineOf } from "@/components/charts/history";
import {
  HistoryUnavailable,
  historyCode
} from "@/components/charts/history-state";
import { Meter } from "@/components/charts/meter";
import { Sparkline } from "@/components/charts/sparkline";
import { Labels, Place } from "@/components/fleet";
import { Link } from "@/components/link";
import { Badge, TimeAgo } from "@/components/page";
import { hostNow } from "@/components/servers/stats";
import { isBehind } from "@/components/servers/versions";
import { Button } from "@/components/ui/button";
import { Card, CardFooter, CardHeader } from "@/components/ui/card";
import { Filters } from "@/components/ui/field";
import { IconButton } from "@/components/ui/icon-button";
import { StatusDot } from "@/components/ui/status";
import { EmptyRow, Table } from "@/components/ui/table";
import { NoValue } from "@/components/ui/text";
import type { components } from "@/lib/api/schema";
import { cx } from "@/lib/cx";
import { usePathname, useRouter, useSearchParams } from "@/lib/navigation";
import { pluralize } from "@/lib/text";
import { issuesOf } from "./issues";
import { TOP_SERVERS, useServersNow } from "./use-fleet";

type Server = components["schemas"]["ServerSummary"];

const CAPPED = `Only the ${TOP_SERVERS} busiest servers have figures`;

// The values one label takes across servers, sorted.
export const labelValues = (servers: Server[], key: string): string[] => {
  return [
    ...new Set(
      servers.map((s) => s.labels[key]).filter((v): v is string => !!v)
    )
  ].sort();
};

// Every server with what it does now, narrowed by the filters in the URL:
// the search as you type, the selects as you pick.
export const ServersTable = ({
  servers,
  release,
  onIssues
}: {
  servers: Server[];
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

  const regions = labelValues(servers, "region");
  const providers = labelValues(servers, "provider");
  const roles = [...new Set(servers.flatMap((s) => s.roles))].sort();
  const silent = servers.filter((s) => s.stale).length;

  const shown = servers.filter((s) => {
    const hay = [
      s.name,
      s.hostname,
      ...Object.entries(s.labels).map(([k, v]) => `${k}=${v}`)
    ]
      .join(" ")
      .toLowerCase();
    return (
      (!q || hay.includes(q)) &&
      (!region || s.labels.region === region) &&
      (!provider || s.labels.provider === provider) &&
      (!role || s.roles.includes(role)) &&
      (!silentOnly || s.stale)
    );
  });

  // Filters replace the URL, so the list keeps its place and focus stays on
  // the control.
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
        <Filters align="center" onSubmit={(e) => e.preventDefault()}>
          <SearchBox
            value={search.get("q") ?? ""}
            onChange={(v) => setParam("q", v)}
          />
          <Pick
            label="Region"
            all="All regions"
            value={region}
            options={regions}
            onChange={(v) => setParam("region", v)}
          />
          {providers.length > 0 && (
            <Pick
              label="Provider"
              all="All providers"
              value={provider}
              options={providers}
              onChange={(v) => setParam("provider", v)}
            />
          )}
          {roles.length > 0 && (
            <Pick
              label="Role"
              all="All roles"
              value={role}
              options={roles}
              onChange={(v) => setParam("role", v)}
            />
          )}
          <Button
            type="button"
            pressed={silentOnly}
            onClick={() => setParam("silent", silentOnly ? "" : "1")}
          >
            Only silent <span className="font-mono">{silent}</span>
          </Button>
        </Filters>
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

// One server's row. A silent one keeps full ink, so its last figures stay
// readable, and says so in words and with a mark on its edge.
const ServerRow = ({
  server: s,
  host: h,
  release,
  capped,
  onIssues
}: {
  server: Server;
  host: ReturnType<typeof hostNow>;
  release: string | null;
  capped: boolean;
  onIssues: () => void;
}) => {
  const issues = issuesOf(s, release);
  return (
    <tr className={cx(s.stale && "bg-warn-soft")}>
      <th scope="row" className={cx(s.stale && "border-l-2 border-warn")}>
        <div className="flex items-center gap-2.5">
          {s.stale ? (
            <StatusDot tone="warn" label="Silent" />
          ) : s.reporting ? (
            <StatusDot tone="ok" label="Reporting" />
          ) : (
            <StatusDot tone="mute" label="No agent yet" />
          )}
          <div className="flex min-w-0 flex-col">
            <div className="flex items-center gap-1.5">
              <Link href={`/servers/${s.id}`}>{s.short_name}</Link>
              {s.stale && <Badge tone="warn">Silent</Badge>}
              {issues.length > 0 && (
                <IconButton
                  icon="warn"
                  dense
                  label={`${s.short_name}: ${issues.map((i) => i.badge).join(", ")}`}
                  onClick={onIssues}
                />
              )}
            </div>
            {s.hostname !== s.short_name && (
              <span className="font-mono text-2xs font-normal whitespace-nowrap text-ink-muted">
                {s.hostname}
              </span>
            )}
          </div>
        </div>
      </th>
      <td className="whitespace-nowrap">
        <Place server={s} />
        {s.labels.provider && (
          <div className="text-xs text-ink-muted">{s.labels.provider}</div>
        )}
      </td>
      <td>
        <div className="flex max-w-52 flex-wrap gap-1">
          {s.roles.map((r) => (
            <Badge key={r}>{r}</Badge>
          ))}
          <Labels labels={s.labels} />
        </div>
      </td>
      <td className="text-end">{s.running}</td>
      <td>
        {h.cpuPercent != null ? (
          <>
            <div className="flex min-w-42 items-center gap-2">
              <Meter
                value={h.cpuPercent}
                max={100}
                tone="level"
                className="w-14"
              />
              <span className="w-9 text-end">
                {formatValue(h.cpuPercent, "percent")}
              </span>
              <Sparkline
                points={h.cpuLine?.points ?? []}
                max={100}
                className="block h-5 w-14"
              />
            </div>
            {h.cores != null && h.coresUsed != null && (
              <span className="text-xs text-ink-muted">
                {h.coresUsed.toFixed(1)} of ≈{h.cores} cores
              </span>
            )}
          </>
        ) : (
          <NoFigure capped={capped} />
        )}
      </td>
      <td>
        {h.memoryPercent != null ? (
          <>
            <Meter
              value={h.memoryPercent}
              max={100}
              tone="level"
              className="w-24"
            />
            <span className="text-xs whitespace-nowrap text-ink-muted">
              {formatValue(h.memory, "bytes")}
              {h.memoryTotal != null &&
                ` / ≈${formatValue(h.memoryTotal, "bytes")}`}
            </span>
          </>
        ) : (
          <NoFigure capped={capped} />
        )}
      </td>
      <td className="whitespace-nowrap">
        {h.disk != null ? (
          formatValue(h.disk, "bytes")
        ) : (
          <NoFigure capped={capped} />
        )}
      </td>
      <td className="text-end">
        {h.load != null ? h.load.toFixed(2) : <NoFigure capped={capped} />}
      </td>
      <td className="whitespace-nowrap">
        {s.agent_version ? (
          <Badge
            mono
            tone={isBehind(s.agent_version, release) ? "warn" : undefined}
          >
            {s.agent_version}
          </Badge>
        ) : (
          <span className="text-ink-muted">No agent yet</span>
        )}
        <div
          className={cx("text-xs", s.stale ? "text-warn" : "text-ink-muted")}
        >
          {s.stale ? "silent · seen " : "seen "}
          <TimeAgo time={s.last_seen_at} />
        </div>
      </td>
    </tr>
  );
};

// A figure the history does not have: a dash with the reason when the
// split left the server out, else "no data".
const NoFigure = ({ capped }: { capped: boolean }) => {
  return capped ? (
    // biome-ignore lint/a11y/noNoninteractiveTabindex: focus is how a keyboard reads the reason
    <span data-tooltip={CAPPED} tabIndex={0}>
      <NoValue label={CAPPED} />
    </span>
  ) : (
    <span className="text-ink-muted">no data</span>
  );
};

// The search box, applied as you type (useTypedFilter).
const SearchBox = ({
  value,
  onChange
}: {
  value: string;
  onChange: (value: string) => void;
}) => {
  const [text, setText] = useTypedFilter(value, onChange);
  return (
    <>
      <label htmlFor="q" className="sr-only">
        Search servers
      </label>
      <input
        type="search"
        id="q"
        name="q"
        value={text}
        onChange={(e) => setText(e.currentTarget.value)}
        placeholder="Name, hostname or label"
      />
    </>
  );
};

// A select that narrows the list as soon as it changes, with its label for
// screen readers.
const Pick = ({
  label,
  all,
  value,
  options,
  onChange
}: {
  label: string;
  all: string;
  value: string;
  options: string[];
  onChange: (value: string) => void;
}) => {
  const id = `pick-${label.toLowerCase()}`;
  return (
    <>
      <label htmlFor={id} className="sr-only">
        {label}
      </label>
      <select id={id} value={value} onChange={(e) => onChange(e.target.value)}>
        <option value="">{all}</option>
        {options.map((o) => (
          <option key={o} value={o}>
            {o}
          </option>
        ))}
      </select>
    </>
  );
};
