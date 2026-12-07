import { Icon } from "@/components/icon";
import { Link } from "@/components/link";
import { Badge } from "@/components/page";
import { Card, CardHeader } from "@/components/ui/card";
import { dotClass } from "@/components/ui/status";
import { Truncate } from "@/components/ui/text";
import type { components } from "@/lib/api/schema";

export const FleetAside = ({
  list
}: {
  list: components["schemas"]["ServerSummary"][];
}) => {
  const reporting = list.filter((s) => s.reporting && !s.stale);
  const silent = list.filter((s) => s.stale);
  return (
    <aside
      className="flex min-w-0 grow basis-75 flex-col gap-4"
      aria-label="Fleet"
    >
      <Card>
        <CardHeader title="Fleet today">
          <Link href="/servers" className="text-xs font-normal">
            All servers
          </Link>
        </CardHeader>
        <ul>
          <FleetRow
            tone="ok"
            label={`${reporting.length} reporting`}
            names={reporting.map((s) => s.short_name).join(", ")}
          />
          <FleetRow
            tone="warn"
            label={`${silent.length} silent`}
            names={silent.map((s) => s.short_name).join(", ")}
          />
        </ul>
      </Card>
      {list.some((s) => s.agent_version) && (
        <Card>
          <CardHeader title="Agent versions" />
          <div className="flex flex-wrap gap-1.5 p-4">
            {[...new Set(list.map((s) => s.agent_version).filter(Boolean))]
              .sort()
              .map((v) => (
                <Badge key={v} mono>
                  <Icon name="servers" />
                  {v}
                </Badge>
              ))}
          </div>
        </Card>
      )}
    </aside>
  );
};

const FleetRow = ({
  tone,
  label,
  names
}: {
  tone: "ok" | "warn";
  label: string;
  names: string;
}) => {
  return (
    <li className="flex items-center gap-3 border-b border-line px-4 py-3 last:border-b-0">
      <span className={dotClass(tone)} aria-hidden="true" />
      <span className="whitespace-nowrap">{label}</span>
      {names && (
        <span className="min-w-0 flex-1 text-end text-xs text-ink-muted">
          <Truncate text={names} />
        </span>
      )}
    </li>
  );
};
