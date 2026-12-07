import { Icon } from "@/components/icon";
import type { QueryResult } from "@/lib/api/queries";
import { shortDate } from "@/lib/time";

type Warning = QueryResult["warnings"][number];

export const ResultWarnings = ({
  shortened,
  others,
  from
}: {
  shortened: Warning | undefined;
  others: Warning[];
  from: number;
}) => (
  <div
    className="flex flex-col gap-1 border-t border-line px-4 py-2.5 text-xs"
    role="status"
  >
    {shortened && (
      <span className="flex items-center gap-2">
        <Icon name="warn" size={14} className="text-warn" />
        <span className="font-mono text-warn">W_RANGE_SHORTENED</span>
        <span>
          {shortened.message}, so this reads from {shortDate(from * 1000)}.
        </span>
      </span>
    )}
    {others.map((w) => (
      <span key={w.message} className="flex items-center gap-2">
        <Icon name="warn" size={14} className="text-warn" />
        <span>{w.message}</span>
      </span>
    ))}
  </div>
);
