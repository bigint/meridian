import Link from "next/link";
import { useMemo } from "react";
import { Icon, type IconName } from "@/components/icon";
import { badgeClass } from "@/components/ui/badge";
import { ButtonLink } from "@/components/ui/button";
import { CardHeader } from "@/components/ui/card";
import type { Tone } from "@/components/ui/tone";
import type { components } from "@/lib/api/schema";
import { cx } from "@/lib/cx";
import { pluralize } from "@/lib/text";
import { clockUtc } from "@/lib/time";
import { byId, type Cells, cellsOf } from "./cells";

type Board = components["schemas"]["Board"];
type BoardService = components["schemas"]["BoardService"];
type BoardServer = components["schemas"]["BoardServer"];
type BoardCell = components["schemas"]["BoardCell"];
type AttentionItem = components["schemas"]["AttentionItem"];

const rolesIn = (cell: BoardCell, state: string): string[] => {
  return Object.entries(cell.role_states)
    .filter(([, s]) => s === state)
    .map(([role]) => role);
};

// How long, roughly: "40 min", "3 h", "2 days".
export const silentFor = (from: Date, now: Date): string => {
  const s = Math.max(Math.round((now.getTime() - from.getTime()) / 1000), 0);
  if (s < 3600) return `${Math.max(Math.floor(s / 60), 1)} min`;
  if (s < 86400) return `${Math.floor(s / 3600)} h`;
  return pluralize(Math.floor(s / 86400), "day");
};

// A failed deployment that is still its service's newest, for the
// attention list.
type FailedDeploy = {
  id: number;
  service: { id: number; name: string };
  error: string | null;
  serving?: number;
};

// One thing that needs attention: what kind, a plain sentence, what it
// means, and where to go next.
const AttentionRow = ({
  tone,
  icon,
  word,
  sentence,
  detail,
  action
}: {
  tone: Tone;
  icon: IconName;
  word: string;
  sentence: React.ReactNode;
  detail: React.ReactNode;
  action: React.ReactNode;
}) => {
  return (
    <li className="flex min-w-0 items-center gap-3 border-b border-line px-4 py-3 last:border-b-0">
      <span className={cx(badgeClass(tone), "w-19 shrink-0")}>
        <Icon name={icon} />
        {word}
      </span>
      <div className="flex min-w-0 flex-1 flex-col gap-0.5">
        <span className="wrap-anywhere">{sentence}</span>
        <span className="text-xs wrap-anywhere text-ink-muted">{detail}</span>
      </div>
      <div className="shrink-0">{action}</div>
    </li>
  );
};

const link = "text-accent hover:underline";

const DriftRow = ({
  item,
  services,
  servers,
  cells,
  now
}: {
  item: AttentionItem;
  services: Map<number, BoardService>;
  servers: Map<number, BoardServer>;
  cells: Cells;
  now: Date;
}) => {
  const service = item.service_id ? services.get(item.service_id) : undefined;
  const server = item.server_id ? servers.get(item.server_id) : undefined;
  const cell =
    item.service_id && item.server_id
      ? cells(item.service_id, item.server_id)
      : undefined;
  const serviceName = service && (
    <Link href={`/services/${service.id}`} className={link}>
      {service.name}
    </Link>
  );
  const serverName = server && (
    <Link
      href={`/servers/${server.id}`}
      className={cx(link, "font-mono text-xs")}
      data-tooltip={server.name}
    >
      {server.short_name}
    </Link>
  );
  const roleStates = cell ? Object.values(cell.role_states) : [];
  const openService = service && (
    <ButtonLink href={`/services/${service.id}`} size="small">
      Open service
    </ButtonLink>
  );

  switch (item.state) {
    case "missing": {
      const roles = cell ? rolesIn(cell, "missing") : [];
      return (
        <AttentionRow
          tone="bad"
          icon="missing"
          word="Missing"
          sentence={
            roleStates.every((s) => s === "missing") ? (
              <>
                {serviceName} is missing on {serverName}
              </>
            ) : (
              <>
                {serviceName}&apos;s <code>{roles.join(", ")}</code> role is
                missing on {serverName}
              </>
            )
          }
          detail="Meridian places it there, but nothing is running. A deploy may have failed, or the container stopped."
          action={openService}
        />
      );
    }
    case "drifted":
      return (
        <AttentionRow
          tone="warn"
          icon="drifted"
          word="Drifted"
          sentence={
            <>
              {serviceName} is drifted on {serverName}
            </>
          }
          detail={
            <>
              Runs <code>{cell?.versions.join(", ")}</code>
              {cell?.release && (
                <>
                  , should run <code>{cell.release}</code>
                </>
              )}
              . A deploy may still be rolling out, or it stopped part-way.
            </>
          }
          action={openService}
        />
      );
    case "stray": {
      const roles = cell ? rolesIn(cell, "stray") : [];
      return (
        <AttentionRow
          tone="info"
          icon="stray"
          word="Stray"
          sentence={
            roleStates.every((s) => s === "stray") ? (
              <>
                {serviceName} is running on {serverName}, but Meridian
                doesn&apos;t place it there
              </>
            ) : (
              <>
                {serviceName} runs its{" "}
                <code>{roles.filter(Boolean).join(", ") || "unnamed"}</code>{" "}
                role on {serverName}, but Meridian doesn&apos;t place that role
                there
              </>
            )
          }
          detail="Left over from before a move, or started by hand."
          action={
            server && (
              <ButtonLink href={`/servers/${server.id}`} size="small">
                Inspect on {server.short_name}
              </ButtonLink>
            )
          }
        />
      );
    }
    default: {
      const seen = server?.last_seen_at ? new Date(server.last_seen_at) : null;
      return (
        <AttentionRow
          tone="warn"
          icon="stale"
          word="Silent"
          sentence={
            server ? (
              seen ? (
                <>
                  {serverName} has been silent for {silentFor(seen, now)}
                </>
              ) : (
                <>{serverName}&apos;s agent stopped reporting</>
              )
            ) : (
              <>{pluralize(item.count, "agent")} stopped reporting</>
            )
          }
          detail={
            server
              ? `${seen ? `Last report at ${clockUtc(seen)}. ` : ""}${pluralize(item.count, "service")} can't be checked there until it's back.`
              : "Their servers can't be checked until they report again. The Agents page lists them."
          }
          action={
            <ButtonLink href="/agents" size="small">
              Check agent
            </ButtonLink>
          }
        />
      );
    }
  }
};

// What needs attention: the board's drift, then deploys that failed and are
// still their service's newest.
export const Attention = ({
  board,
  failed = []
}: {
  board: Board;
  failed?: FailedDeploy[];
}) => {
  const services = useMemo(() => byId(board.services), [board]);
  const servers = useMemo(() => byId(board.servers), [board]);
  const cells = useMemo(() => cellsOf(board), [board]);
  const total = board.attention.length + failed.length;
  if (total === 0) return null;
  const now = new Date();
  return (
    <section
      className="min-w-0 rounded-card border border-line bg-canvas"
      aria-labelledby="attention"
    >
      <CardHeader id="attention" title="Needs attention">
        <span className="text-xs font-normal text-ink-muted">
          {pluralize(total, "item")}
        </span>
      </CardHeader>
      <ul>
        {board.attention.map((item) => (
          <DriftRow
            key={`${item.state}-${item.service_id}-${item.server_id}`}
            item={item}
            services={services}
            servers={servers}
            cells={cells}
            now={now}
          />
        ))}
        {failed.map((d) => (
          <AttentionRow
            key={`failed-${d.id}`}
            tone="bad"
            icon="bad"
            word="Failed"
            sentence={
              <>
                <Link href={`/services/${d.service.id}`} className={link}>
                  {d.service.name}
                </Link>{" "}
                deploy{" "}
                <Link href={`/deployments/${d.id}`} className={link}>
                  #{d.id}
                </Link>{" "}
                failed
              </>
            }
            detail={[
              d.error,
              d.serving ? `#${d.serving} is still serving.` : null
            ]
              .filter(Boolean)
              .join(d.error?.match(/[.!?]$/) ? " " : ". ")}
            action={
              <ButtonLink href={`/deployments/${d.id}`} size="small">
                Open build log
              </ButtonLink>
            }
          />
        ))}
      </ul>
    </section>
  );
};
