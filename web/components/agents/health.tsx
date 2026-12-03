import { Key, StackBar } from "@/components/charts/stack-bar";
import { StatGrid, StatTile } from "@/components/charts/stat-tile";
import { TimeAgo } from "@/components/page";
import type { components } from "@/lib/api/schema";
import { type ServerSummary, statusOf } from "./fleet";
import { compareVersions, newest } from "./versions";

type Token = components["schemas"]["AgentTokenInfo"];

const mean = (xs: number[]) => xs.reduce((a, b) => a + b, 0) / xs.length;

// The four figures over the agents: how many report, which versions they
// run, how often they report and when a token was last used.
export const AgentHealth = ({
  servers,
  tokens
}: {
  servers: ServerSummary[];
  tokens: Token[];
}) => {
  const reporting = servers.filter((s) => statusOf(s) === "reporting");
  const silent = servers.filter((s) => statusOf(s) === "silent");
  const versions = servers.flatMap((s) =>
    s.agent_version ? [s.agent_version] : []
  );
  const latest = newest(versions);
  const behind = servers.filter(
    (s) =>
      latest && s.agent_version && compareVersions(s.agent_version, latest) < 0
  );
  const counts = new Map<string, number>();
  for (const v of versions) counts.set(v, (counts.get(v) ?? 0) + 1);
  const ordered = [...counts].sort((a, b) => compareVersions(b[0], a[0]));
  const tones = ["ok", "warn", "bad", "mute"] as const;
  const toneOf = (i: number) => tones[Math.min(i, 3)] ?? "mute";

  const intervals = servers.flatMap((s) =>
    s.interval_seconds ? [{ name: s.name, seconds: s.interval_seconds }] : []
  );
  const slowest = intervals.reduce<(typeof intervals)[number] | null>(
    (a, b) => (a && a.seconds >= b.seconds ? a : b),
    null
  );

  const used = tokens
    .filter((t) => t.last_used_at)
    .sort((a, b) =>
      (b.last_used_at ?? "").localeCompare(a.last_used_at ?? "")
    )[0];

  return (
    <StatGrid label="Agent health">
      <StatTile
        label="Reporting"
        value={`${reporting.length} / ${servers.length}`}
        note={
          silent.length
            ? `${silent
                .map((s) => s.name)
                .slice(0, 3)
                .join(", ")} silent`
            : "Every agent is reporting"
        }
      />
      <StatTile
        label="Versions"
        value={latest ?? "–"}
        delta={
          behind.length
            ? { text: `${behind.length} to update`, tone: "bad" }
            : undefined
        }
        note={
          ordered.length ? (
            <span className="flex flex-wrap gap-x-3 gap-y-1">
              {ordered.map(([v, n], i) => (
                <span key={v} className="inline-flex items-center gap-1.5">
                  <Key tone={toneOf(i)} />
                  {n} on {v}
                </span>
              ))}
            </span>
          ) : (
            "No agent has reported yet"
          )
        }
      >
        {ordered.length > 0 && (
          <StackBar
            className="my-2"
            parts={ordered.map(([v, n], i) => ({
              label: v,
              value: n,
              tone: toneOf(i)
            }))}
          />
        )}
      </StatTile>
      <StatTile
        label="Report interval"
        value={
          intervals.length
            ? `${Number(mean(intervals.map((i) => i.seconds)).toFixed(1))} s`
            : "–"
        }
        note={
          slowest && intervals.length > 1
            ? `slowest ${slowest.name}, ${slowest.seconds} s`
            : "Set by each agent"
        }
      />
      <StatTile
        label="Last token use"
        value={used ? <TimeAgo time={used.last_used_at} /> : "never"}
        note={
          used ? <span className="font-mono">{used.label}</span> : undefined
        }
      />
    </StatGrid>
  );
};
