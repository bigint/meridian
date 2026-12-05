import { Avatar } from "@/components/avatar";
import { Icon } from "@/components/icon";
import { Link } from "@/components/link";
import { Badge } from "@/components/page";
import { Card, CardHeader } from "@/components/ui/card";
import { Row } from "@/components/ui/row";
import type { components } from "@/lib/api/schema";
import { pluralize } from "@/lib/text";
import { clock, dayKey, longDate, weekday } from "@/lib/time";
import { actionLabel, kindIcon, kindLabel, kindOf, subjectHref } from "./kinds";

type EventInfo = components["schemas"]["EventInfo"];

const DAY = 24 * 60 * 60 * 1000;

// A day's heading: Today, Yesterday, or the weekday and date, in UTC.
const dayTitle = (day: string, now: Date): string => {
  if (day === dayKey(now)) return "Today";
  if (day === dayKey(now.getTime() - DAY)) return "Yesterday";
  return `${weekday(day)}, ${longDate(day)}`;
};

// One event: what kind it is, who did it, what they did (a link to its
// subject when it has a page), its action and its time.
const EventRow = ({ event }: { event: EventInfo }) => {
  const kind = kindOf(event.action);
  const href = subjectHref(event);
  const label = kindLabel(kind);
  return (
    <Row align="start">
      <span
        className="grid size-8 shrink-0 place-items-center rounded-lg bg-raised text-ink-muted"
        role="img"
        aria-label={label}
        data-tooltip={label}
        // biome-ignore lint/a11y/noNoninteractiveTabindex: focus is how a keyboard reads the kind's tooltip
        tabIndex={0}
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
        <Badge tooltip={event.action}>{actionLabel(event.action)}</Badge>
        <time
          dateTime={event.created_at}
          className="font-mono text-xs text-ink-muted"
        >
          {clock(event.created_at)}
        </time>
      </div>
    </Row>
  );
};

// The page's events, a card for each day, newest first. The day's times
// are UTC, which its header says once.
export const Days = ({ events }: { events: EventInfo[] }) => {
  const days = new Map<string, EventInfo[]>();
  for (const event of events) {
    const day = dayKey(event.created_at);
    days.set(day, [...(days.get(day) ?? []), event]);
  }
  const now = new Date();
  return (
    <>
      {[...days].map(([day, list]) => {
        const title = dayTitle(day, now);
        const relative = title === "Today" || title === "Yesterday";
        return (
          <Card
            key={day}
            as="section"
            aria-label={`${weekday(day)} ${longDate(day)}`}
          >
            <CardHeader title={title}>
              <span className="text-xs font-normal text-ink-muted">
                {relative && `${longDate(day)} · `}
                {pluralize(list.length, "event")} · times in UTC
              </span>
            </CardHeader>
            <ul>
              {list.map((event) => (
                <EventRow key={event.id} event={event} />
              ))}
            </ul>
          </Card>
        );
      })}
    </>
  );
};
