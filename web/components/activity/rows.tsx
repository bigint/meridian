import Link from "next/link";
import { Avatar } from "@/components/avatar";
import { Icon } from "@/components/icon";
import { Badge } from "@/components/page";
import { Card, CardHeader } from "@/components/ui/card";
import { Row } from "@/components/ui/row";
import type { components } from "@/lib/api/schema";
import { kindIcon, kindLabel, kindOf, subjectHref } from "./kinds";

type EventInfo = components["schemas"]["EventInfo"];

const DAY = 24 * 60 * 60 * 1000;

// A day's heading: Today, Yesterday, or the weekday and date, in UTC.
const dayTitle = (day: string, now: Date): string => {
  const today = now.toISOString().slice(0, 10);
  const yesterday = new Date(now.getTime() - DAY).toISOString().slice(0, 10);
  if (day === today) return "Today";
  if (day === yesterday) return "Yesterday";
  return new Date(`${day}T00:00:00Z`).toLocaleDateString("en-US", {
    weekday: "long",
    month: "long",
    day: "numeric",
    timeZone: "UTC"
  });
};

// One event: what kind it is, who did it, what they did (a link to its
// subject when it has a page), its action and its time.
const EventRow = ({ event }: { event: EventInfo }) => {
  const kind = kindOf(event.action);
  const href = subjectHref(event);
  return (
    <Row align="start">
      <span
        className="grid size-8 shrink-0 place-items-center rounded-lg bg-raised text-ink-muted"
        data-tooltip={kindLabel(kind)}
      >
        <Icon name={kindIcon(kind)} />
      </span>
      <div className="flex min-w-0 flex-1 flex-col gap-0.5">
        <div className="flex flex-wrap items-center gap-x-2 gap-y-1">
          <Avatar name={event.actor_name} small />
          <span className="font-medium">{event.actor_name}</span>
          {href ? (
            <Link href={href}>{event.summary}</Link>
          ) : (
            <span>{event.summary}</span>
          )}
        </div>
      </div>
      <div className="flex shrink-0 flex-col items-end gap-0.5">
        <Badge mono>{event.action}</Badge>
        <time
          dateTime={event.created_at}
          className="font-mono text-xs text-ink-muted"
        >
          {event.created_at.slice(11, 16)}
        </time>
      </div>
    </Row>
  );
};

// The page's events, a card for each day, newest first.
export const Days = ({ events }: { events: EventInfo[] }) => {
  const days = new Map<string, EventInfo[]>();
  for (const event of events) {
    const day = event.created_at.slice(0, 10);
    days.set(day, [...(days.get(day) ?? []), event]);
  }
  const now = new Date();
  return (
    <>
      {[...days].map(([day, list]) => (
        <Card key={day} as="section" aria-label={day}>
          <CardHeader>
            <span>{dayTitle(day, now)}</span>
            <span className="text-xs font-normal text-ink-muted">
              <span className="font-mono">{day}</span> · {list.length}{" "}
              {list.length === 1 ? "event" : "events"}
            </span>
          </CardHeader>
          <ul>
            {list.map((event) => (
              <EventRow key={event.id} event={event} />
            ))}
          </ul>
        </Card>
      ))}
    </>
  );
};
