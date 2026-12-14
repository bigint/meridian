import { formatValue } from "@/components/charts/format";
import { Meter } from "@/components/charts/meter";
import { Sparkline } from "@/components/charts/sparkline";
import { Labels, Place } from "@/components/fleet";
import { Link } from "@/components/link";
import { Badge, TimeAgo } from "@/components/page";
import type { hostNow } from "@/components/servers/stats";
import { isBehind } from "@/components/servers/versions";
import { IconButton } from "@/components/ui/icon-button";
import { StatusDot } from "@/components/ui/status";
import { NoValue } from "@/components/ui/text";
import type { ServerSummary } from "@/lib/api/types";
import { cx } from "@/lib/cx";
import { issuesOf } from "./issues";
import { TOP_SERVERS } from "./use-fleet";

type Server = ServerSummary;

export const CAPPED = `Only the ${TOP_SERVERS} busiest servers have figures`;

export const ServerRow = ({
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
        {s.roles.includes("node") && !s.region && (
          <div>
            <Badge tone="info">Needs a region</Badge>
          </div>
        )}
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
