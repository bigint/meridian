import type { ChartTone } from "@/components/charts/format";
import { formatValue } from "@/components/charts/format";
import { Key, StackBar } from "@/components/charts/stack-bar";
import { Facts } from "@/components/ui/facts";
import type { components } from "@/lib/api/schema";

type TopRow = components["schemas"]["HistoryTopRow"];

const CLASSES: {
  label: string;
  tone: ChartTone;
  test: (s: number) => boolean;
}[] = [
  { label: "2xx", tone: "ok", test: (s) => s < 300 },
  { label: "3xx", tone: "1", test: (s) => s >= 300 && s < 400 },
  { label: "4xx", tone: "warn", test: (s) => s >= 400 && s < 500 },
  { label: "5xx", tone: "bad", test: (s) => s >= 500 }
];

// The range's responses by status class, and the path behind most 5xx.
export const StatusCodes = ({
  rows,
  paths
}: {
  rows: TopRow[];
  paths: TopRow[] | undefined;
}) => {
  const total = rows.reduce((sum, r) => sum + r.requests, 0);
  const parts = CLASSES.map((c) => ({
    label: c.label,
    tone: c.tone,
    value: rows
      .filter((r) => c.test(Number(r.key)))
      .reduce((sum, r) => sum + r.requests, 0)
  }));
  const fivexx = parts[3]?.value ?? 0;
  // The path that answered most of the 5xx, when one did.
  const worst = [...(paths ?? [])].sort((a, b) => b.errors - a.errors)[0];
  const mostly =
    worst && fivexx > 0 && worst.errors * 2 > fivexx ? worst.key || "/" : null;
  if (total === 0) {
    return (
      <p className="p-4 text-xs text-ink-muted">No requests in this range.</p>
    );
  }
  return (
    <>
      <div className="flex flex-col gap-4 p-4">
        <StackBar parts={parts} />
        <Facts>
          {parts.map((p) => (
            <div key={p.label} className="contents">
              <dt className="inline-flex items-center gap-1.5">
                <Key tone={p.tone} /> {p.label}
              </dt>
              <dd>
                {formatValue(p.value, "count")} ·{" "}
                {formatValue((p.value / total) * 100, "percent")}
                {p.label === "5xx" && mostly && (
                  <>
                    {" "}
                    · mostly <span className="font-mono">{mostly}</span>
                  </>
                )}
              </dd>
            </div>
          ))}
        </Facts>
      </div>
      <div className="mt-auto border-t border-line px-4 py-2.5 text-xs text-ink-muted">
        Counted by the proxy from every request it served.
      </div>
    </>
  );
};
