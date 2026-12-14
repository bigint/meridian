import { useInfiniteQuery, useQuery } from "@tanstack/react-query";
import { useState } from "react";
import { useCrumbs } from "@/components/crumbs";
import { Link } from "@/components/link";
import { Empty, PageHeader } from "@/components/page";
import { Pending } from "@/components/pending";
import { Button } from "@/components/ui/button";
import { Card } from "@/components/ui/card";
import { queries } from "@/lib/api/queries";
import type { AuditKind, AuditRow } from "@/lib/api/types";
import { cx } from "@/lib/cx";
import { clock, dayKey, longDate, longTime } from "@/lib/time";

// What a row says after its actor; `%` is where the target goes.
const ACTIONS: Record<string, string> = {
  "cloudflare.token_delete": "removed the Cloudflare token",
  "cloudflare.token_set": "saved the Cloudflare token",
  "database.history_delete": "deleted history",
  "database.retention": "changed how long history is kept",
  "deployment.cancel": "cancelled a deployment of %",
  "deployment.retry": "retried a deployment of %",
  "deployment.rollback": "rolled back %",
  "domain.add": "added a domain to %",
  "domain.remove": "removed a domain from %",
  "github.app_delete": "removed the GitHub app",
  "github.app_set": "saved the GitHub app",
  "invite.accept": "accepted an invite",
  "invite.create": "made an invite link",
  "invite.revoke": "revoked an invite",
  "join_token.create": "made a join token",
  "notifications.delete": "removed notifications",
  "notifications.set": "saved notifications",
  "project.create": "created the project %",
  "project.delete": "deleted the project %",
  "project.layout": "moved things on the canvas of %",
  "project.notifications": "changed their notifications for %",
  "project.update": "changed the project %",
  "reset.accept": "reset their password with a link",
  "reset.create": "made a reset link for %",
  "server.builds": "changed the builds of %",
  "server.delete": "removed the server %",
  "server.edge": "changed the edge of %",
  "server.location": "changed the location of %",
  "server.region": "changed the region of %",
  "service.apply": "applied changes to %",
  "service.auto_deploy": "changed auto deploy on %",
  "service.create": "created the service %",
  "service.delete": "deleted the service %",
  "service.deploy_latest": "deployed the latest commit to %",
  "service.deploy_push": "deployed a push to %",
  "service.draft_discard": "discarded changes to %",
  "service.nodes": "changed where % runs",
  "service.project_move": "moved % to another project",
  "service.redeploy": "redeployed %",
  "service.registry_delete": "removed the registry login of %",
  "service.registry_set": "saved a registry login for %",
  "service.update": "changed %",
  "service.volume_delete": "removed the volume of %",
  "service.volume_set": "saved a volume for %",
  "session.sign_in": "signed in",
  "session.sign_in_failed": "failed to sign in",
  "session.sign_out": "signed out",
  "settings.location": "changed Meridian's location",
  "settings.user": "changed their account",
  "user.remove": "removed the user %",
  "user.role": "changed the role of %",
  "variables.update": "changed variables on %"
};

// What a target is called once it is gone.
const NO_NAME: Record<string, string> = {
  deployment: "a service",
  project: "a project",
  server: "a server",
  service: "a service",
  user: "a user"
};

const KINDS: Array<[AuditKind | "", string]> = [
  ["", "Everything"],
  ["deploys", "Deploys"],
  ["services", "Services"],
  ["people", "People"],
  ["settings", "Servers and settings"]
];

const WEEKDAYS = [
  "Sunday",
  "Monday",
  "Tuesday",
  "Wednesday",
  "Thursday",
  "Friday",
  "Saturday"
] as const;

const UUID = /^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$/;

const text = (value: unknown): string => {
  if (typeof value === "string") return value;
  if (Array.isArray(value)) return value.map(text).join(", ");
  return JSON.stringify(value);
};

const fields = (row: AuditRow): Record<string, unknown> => {
  const d = row.details;
  return typeof d === "object" && d !== null && !Array.isArray(d)
    ? (d as Record<string, unknown>)
    : {};
};

const list = (value: unknown): Array<unknown> => {
  return Array.isArray(value) ? value : [];
};

// Keys already in the sentence or of no use to a reader.
const SKIP = new Set(["name", "deployment", "from", "to", "kind"]);

// The details as one short line.
const detail = (row: AuditRow): string => {
  const d = fields(row);
  const commit = [
    row.commit_sha?.slice(0, 7),
    row.commit_message?.split("\n")[0]
  ];
  switch (row.action) {
    case "variables.update":
      return [
        ...list(d.added).map((v) => `+${text(v)}`),
        ...list(d.changed).map((v) => `~${text(v)}`),
        ...list(d.removed).map((v) => `−${text(v)}`)
      ].join(" ");
    case "user.role":
      return `${text(d.from)} → ${text(d.to)}`;
    case "service.nodes": {
      const n = list(d.nodes).length;
      return n === 1 ? "1 server" : `${n} servers`;
    }
    case "server.location":
    case "settings.location":
      return `${text(d.latitude)}, ${text(d.longitude)}`;
    case "session.sign_in":
      return d.setup === true ? "at setup" : "";
    case "domain.add":
    case "domain.remove":
      return text(d.name);
  }
  const rest = Object.entries(d).flatMap(([key, value]) => {
    if (SKIP.has(key) || value === null || value === "") return [];
    if (typeof value === "object" && !Array.isArray(value)) return [];
    if (typeof value === "string" && UUID.test(value)) return [];
    if (typeof value === "boolean") {
      return [`${key.replaceAll("_", " ")} ${value ? "on" : "off"}`];
    }
    if (typeof value === "number") {
      return [`${key.replaceAll("_", " ")} ${value}`];
    }
    return [text(value)];
  });
  return [...commit, ...rest].filter(Boolean).join(" ");
};

const targetHref = (row: AuditRow): string | null => {
  if (!row.target_id || !row.target_name) return null;
  switch (row.target_kind) {
    case "service":
      return `/services/${row.target_id}`;
    case "deployment":
      return `/deployments/${row.target_id}`;
    case "server":
      return `/servers/${row.target_id}`;
    case "project":
      return `/projects/${row.target_id}`;
    case "user":
      return "/users";
    default:
      return null;
  }
};

const Target = ({ row }: { row: AuditRow }) => {
  const d = fields(row);
  const name =
    row.target_name ??
    (typeof d.name === "string" ? d.name : null) ??
    NO_NAME[row.target_kind ?? ""] ??
    "something";
  const href = targetHref(row);
  if (!href) return <span className="font-medium text-ink">{name}</span>;
  return (
    <Link
      href={href}
      className="font-medium text-ink underline-offset-2 hover:underline"
    >
      {name}
    </Link>
  );
};

const Sentence = ({ row }: { row: AuditRow }) => {
  const known = ACTIONS[row.action] ?? row.action;
  const [before, after] = known.split("%");
  return (
    <span
      className={cx(
        "min-w-0",
        row.action === "session.sign_in_failed" ? "text-bad" : "text-ink-muted"
      )}
    >
      <span className="font-medium text-ink">{row.actor}</span> {before}
      {after !== undefined && (
        <>
          <Target row={row} />
          {after}
        </>
      )}
    </span>
  );
};

const Row = ({ row }: { row: AuditRow }) => {
  const more = detail(row);
  return (
    <li className="grid grid-cols-[3rem_minmax(0,1fr)] items-baseline gap-x-4 gap-y-0.5 border-t border-line/60 px-4 py-2 hover:bg-surface sm:grid-cols-[3rem_minmax(0,1fr)_minmax(0,auto)_9rem]">
      <time
        dateTime={row.at}
        data-tooltip={longTime(row.at)}
        className="font-mono text-xs text-ink-faint"
      >
        {clock(row.at)}
      </time>
      <Sentence row={row} />
      <span
        className="col-start-2 max-w-80 truncate font-mono text-xs text-ink-faint sm:col-start-auto"
        title={more || undefined}
      >
        {more}
      </span>
      <span className="col-start-2 truncate text-control text-ink-faint sm:col-start-auto sm:text-end">
        {row.project_id && row.project_name && (
          <Link
            href={`/projects/${row.project_id}`}
            className="underline-offset-2 hover:text-ink hover:underline"
          >
            {row.project_name}
          </Link>
        )}
      </span>
    </li>
  );
};

const dayLabel = (key: string): string => {
  if (key === dayKey(new Date())) return "Today";
  if (key === dayKey(Date.now() - 86_400_000)) return "Yesterday";
  return `${WEEKDAYS[new Date(key).getUTCDay()]}, ${longDate(key)}`;
};

const byDay = (rows: Array<AuditRow>): Array<[string, Array<AuditRow>]> => {
  const days: Array<[string, Array<AuditRow>]> = [];
  for (const row of rows) {
    const key = dayKey(row.at);
    const last = days.at(-1);
    if (last && last[0] === key) last[1].push(row);
    else days.push([key, [row]]);
  }
  return days;
};

const Day = ({
  day,
  rows,
  first
}: {
  day: string;
  rows: Array<AuditRow>;
  first: boolean;
}) => {
  return (
    <section
      aria-labelledby={`audit-${day}`}
      className={cx(!first && "border-t border-line/60")}
    >
      <h2
        id={`audit-${day}`}
        className="px-4 pt-4 pb-1.5 text-xs font-medium text-ink-muted"
      >
        {dayLabel(day)}
      </h2>
      <ol>
        {rows.map((row) => (
          <Row key={row.id} row={row} />
        ))}
      </ol>
    </section>
  );
};

const Filter = ({
  id,
  label,
  value,
  onChange,
  children
}: {
  id: string;
  label: string;
  value: string;
  onChange: (value: string) => void;
  children: React.ReactNode;
}) => {
  return (
    <>
      <label htmlFor={id} className="sr-only">
        {label}
      </label>
      <select
        id={id}
        className="w-36"
        value={value}
        onChange={(e) => onChange(e.target.value)}
      >
        {children}
      </select>
    </>
  );
};

export const AuditView = () => {
  useCrumbs([{ label: "Audit log" }]);
  const [user, setUser] = useState("");
  const [project, setProject] = useState("");
  const [kind, setKind] = useState<AuditKind | "">("");
  const users = useQuery(queries.users());
  const projects = useQuery(queries.projects());
  const audit = useInfiniteQuery(queries.audit(user, project, kind));
  const rows = audit.data?.pages.flatMap((page) => page.rows) ?? [];
  const filtered = user !== "" || project !== "" || kind !== "";
  const clear = () => {
    setUser("");
    setProject("");
    setKind("");
  };
  return (
    <div className="flex flex-col gap-4">
      <PageHeader
        title="Audit log"
        meta={<span>Every change, newest first. Times are UTC.</span>}
      >
        <Filter
          id="audit-kind"
          label="Kind"
          value={kind}
          onChange={(v) => setKind(v as AuditKind | "")}
        >
          {KINDS.map(([value, label]) => (
            <option key={value} value={value}>
              {label}
            </option>
          ))}
        </Filter>
        <Filter id="audit-user" label="User" value={user} onChange={setUser}>
          <option value="">Every user</option>
          {users.data?.users.map((u) => (
            <option key={u.id} value={u.id}>
              {u.display_name}
            </option>
          ))}
        </Filter>
        <Filter
          id="audit-project"
          label="Project"
          value={project}
          onChange={setProject}
        >
          <option value="">Every project</option>
          {projects.data?.projects.map((p) => (
            <option key={p.id} value={p.id}>
              {p.name}
            </option>
          ))}
        </Filter>
      </PageHeader>
      <Card as="section" aria-label="Events" className="min-w-0 overflow-clip">
        {!audit.data ? (
          <Pending queries={[audit]} />
        ) : rows.length === 0 ? (
          <div className="px-6 py-12">
            {filtered ? (
              <Empty
                title="Nothing matches these filters"
                icon="filter"
                action={
                  <Button type="button" size="small" onClick={clear}>
                    Clear filters
                  </Button>
                }
              >
                Try another kind, user or project.
              </Empty>
            ) : (
              <Empty title="No events yet" icon="audit">
                When someone deploys, changes a service or its variables, signs
                in or invites a user, it shows up here.
              </Empty>
            )}
          </div>
        ) : (
          byDay(rows).map(([day, items], i) => (
            <Day key={day} day={day} rows={items} first={i === 0} />
          ))
        )}
        {audit.hasNextPage && (
          <div className="flex justify-center border-t border-line/60 p-2.5">
            <Button
              type="button"
              size="small"
              variant="plain"
              disabled={audit.isFetchingNextPage}
              onClick={() => void audit.fetchNextPage()}
            >
              Load older events
            </Button>
          </div>
        )}
      </Card>
    </div>
  );
};
