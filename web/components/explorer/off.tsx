import Link from "next/link";
import { Icon, type IconName } from "@/components/icon";
import { ButtonLink } from "@/components/ui/button";
import { toSentence } from "@/lib/text";
import { paint } from "./mql";
import { PAINT } from "./query-input";

const GIVES: {
  icon: IconName;
  title: string;
  text: (s: Words) => string;
}[] = [
  {
    icon: "search",
    title: "Search every service's logs and requests.",
    text: (s) =>
      `Runtime logs from ${s.services}, the build log of every deploy, and every HTTP request Torii served, back ${s.days}.`
  },
  {
    icon: "chart",
    title: "See when it happened.",
    text: () =>
      "Lines by level, and requests by status, over any range from 15 minutes to 30 days."
  },
  {
    icon: "table",
    title: "Open any line.",
    text: () =>
      "Every field, JSON attributes included, with = and ≠ to narrow the query in one click."
  },
  {
    icon: "link",
    title: "Share any view as a link.",
    text: () => "The query and range live in the URL."
  }
];

type Words = { services: string; days: string };

// The explorer while no ClickHouse is connected (409 E_HISTORY_OFF): what
// connecting gives, and the query the link asked for, in place of a result.
export const ExplorerOff = ({
  project,
  services,
  eventDays,
  metricsDays,
  query,
  range
}: {
  project: string;
  services: { id: number; name: string }[];
  eventDays: number | null;
  metricsDays: number | null;
  query: string;
  range: string;
}) => {
  const days =
    eventDays == null ? "" : `${eventDays} ${eventDays === 1 ? "day" : "days"}`;
  const words: Words = {
    services: services.length
      ? toSentence(services.map((s) => s.name)).replace(", and ", " and ")
      : "every service",
    days: days || "as long as you keep them"
  };
  const first = services[0];
  return (
    <div className="flex flex-wrap items-start gap-4">
      <section
        className="flex min-w-0 flex-[2_1_560px] flex-col gap-5 rounded-tile border border-line bg-canvas p-6"
        aria-labelledby="off-h"
      >
        <div className="flex items-start gap-3.5">
          <span className="grid size-10 shrink-0 place-items-center rounded-lg bg-raised text-ink-muted">
            <Icon name="database" size={20} />
          </span>
          <div className="flex min-w-0 flex-col gap-1.5">
            <h2 id="off-h" className="text-base font-semibold">
              Search {project}&apos;s logs and requests
              {days ? ` from the last ${days}` : ""}
            </h2>
            <p className="text-ink-muted">
              Connect ClickHouse in{" "}
              <Link href="/settings/observability">
                Settings → Observability
              </Link>{" "}
              to keep history. Nothing is stored until you do.
            </p>
          </div>
        </div>

        <div className="flex flex-col gap-2.5">
          <span className="text-2xs font-medium tracking-wider text-ink-muted uppercase">
            Connecting gives you
          </span>
          <ul className="grid grid-cols-[repeat(auto-fit,minmax(240px,1fr))] gap-x-5 gap-y-3">
            {GIVES.map((g) => (
              <li key={g.title} className="flex items-start gap-2.5">
                <Icon name={g.icon} className="mt-0.5 shrink-0 text-chart-1" />
                <span>
                  <b className="font-medium">{g.title}</b>{" "}
                  <span className="text-ink-muted">{g.text(words)}</span>
                </span>
              </li>
            ))}
          </ul>
          {metricsDays != null && (
            <p className="text-xs text-ink-muted">
              Connecting also keeps metrics for {metricsDays} days, for the
              history charts on Overview, Traffic, servers and services.
            </p>
          )}
        </div>

        <div className="grid grid-cols-[repeat(auto-fit,minmax(240px,1fr))] gap-4 border-t border-line pt-4">
          <div className="flex flex-col gap-1.5">
            <span className="text-2xs font-medium tracking-wider text-ink-muted uppercase">
              What is stored
            </span>
            <p className="text-control text-ink-muted">
              Every line a service prints, with its level, stream, service,
              deployment, replica and server. Fields of JSON lines become
              attributes you can filter on. Each request keeps its method, path,
              status, duration, bytes and country.
              {eventDays != null && metricsDays != null
                ? ` Logs and requests are kept ${eventDays} days and metrics ${metricsDays} days; you can change both later.`
                : ""}{" "}
              Agents send what they collect to Meridian, which writes it with
              the one login you give it.
            </p>
          </div>
          <div className="flex items-start gap-2.5 rounded-tile border border-line px-3.5 py-3">
            <Icon name="shield" className="mt-0.5 shrink-0 text-ink-muted" />
            <div className="flex flex-col gap-1">
              <span className="font-medium">Output is stored as printed</span>
              <span className="text-control text-ink-muted">
                Meridian doesn&apos;t redact anything. If a service logs a token
                or a customer&apos;s details, it is stored, and anyone who can
                open this project can search it.
              </span>
            </div>
          </div>
        </div>

        <div className="flex flex-wrap items-center gap-2.5">
          <ButtonLink href="/settings/observability" variant="primary">
            <Icon name="database" />
            Connect ClickHouse in Settings
          </ButtonLink>
          {first && (
            <span className="ms-auto text-xs text-ink-muted">
              Live logs keep working without it:{" "}
              <Link
                href={`/services/${first.id}/logs`}
                className="text-accent hover:underline"
              >
                {first.name} logs
              </Link>
            </span>
          )}
        </div>
      </section>

      {query.trim() !== "" && (
        <section
          className="flex min-w-0 flex-[1_1_300px] flex-col rounded-tile border border-line bg-canvas"
          aria-labelledby="conflict-h"
        >
          <div className="flex flex-wrap items-center justify-between gap-2 border-b border-line px-4 py-3 font-medium">
            <span id="conflict-h">When a query finds it off</span>
            <span className="rounded-sm bg-mute-soft px-1.5 py-0.5 font-mono text-xs text-mute">
              409 E_HISTORY_OFF
            </span>
          </div>
          <div className="flex flex-col gap-3 p-4">
            <p className="text-control text-ink-muted">
              A shared explorer link or an API call that runs after ClickHouse
              was disconnected shows this in place of the result.
            </p>
            <div
              className="flex items-start gap-2.5 rounded-tile border border-line px-3.5 py-3"
              role="status"
            >
              <Icon
                name="database"
                className="mt-0.5 shrink-0 text-ink-muted"
              />
              <span>
                Connect ClickHouse in{" "}
                <Link
                  href="/settings/observability"
                  className="text-accent hover:underline"
                >
                  Settings → Observability
                </Link>{" "}
                to keep history.
              </span>
            </div>
            <div className="flex items-center gap-2 overflow-x-auto rounded-lg border border-line bg-surface px-3 py-2.5 font-mono text-xs whitespace-pre">
              <span>
                {paint(query).map((p) => (
                  <span key={p.start} className={PAINT[p.paint]}>
                    {p.text}
                  </span>
                ))}
              </span>
              <span className="ms-auto font-sans text-ink-muted">{range}</span>
            </div>
          </div>
        </section>
      )}
    </div>
  );
};
