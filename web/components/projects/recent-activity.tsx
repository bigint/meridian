import Link from "next/link";
import { TimeAgo } from "@/components/page";
import { Card, CardHeader } from "@/components/ui/card";
import { StatusDot } from "@/components/ui/status";
import { Truncate } from "@/components/ui/text";
import type { Tone } from "@/components/ui/tone";
import type { components } from "@/lib/api/schema";

type Event = components["schemas"]["EventInfo"];

// What kind of thing happened, from the event's action, as a dot's tone and
// its word.
const eventLook = (action: string): { tone: Tone; label: string } => {
  if (action.includes("fail")) return { tone: "bad", label: "Failed" };
  if (action.includes("delet")) return { tone: "bad", label: "Deleted" };
  if (action.includes("deploy")) return { tone: "info", label: "Deploy" };
  return { tone: "mute", label: "Change" };
};

// A project's newest events, with the way to all of them.
export const RecentActivity = ({ events }: { events: readonly Event[] }) => {
  return (
    <Card>
      <CardHeader title="Recent activity">
        <Link href="/events" className="text-xs font-normal">
          All activity
        </Link>
      </CardHeader>
      {events.length === 0 ? (
        <p className="p-4 text-sm text-ink-muted">
          Nothing has happened in this project lately.
        </p>
      ) : (
        <ul>
          {events.map((e) => {
            const look = eventLook(e.action);
            return (
              <li
                key={e.id}
                className="flex items-center gap-3 border-b border-line px-4 py-2.5 text-sm last:border-b-0"
              >
                <StatusDot tone={look.tone} label={look.label} />
                <div className="flex min-w-0 flex-1 flex-col gap-0.5">
                  <Truncate text={e.summary} />
                  <span className="text-xs text-ink-muted">{e.actor_name}</span>
                </div>
                <span className="text-xs whitespace-nowrap text-ink-muted">
                  <TimeAgo time={e.created_at} />
                </span>
              </li>
            );
          })}
        </ul>
      )}
    </Card>
  );
};
