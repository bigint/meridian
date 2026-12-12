import type { HistorySeries } from "@/components/charts/history";
import { cx } from "@/lib/cx";

interface Chip {
  group: string;
  server: string;
  id: string;
  running: boolean;
}

// The groups of the CPU lines, in the API's order: the busiest first.
const chipsOf = (data: HistorySeries): Chip[] =>
  data.series
    .filter((s) => s.metric === "cpu" && s.group && s.group !== "other")
    .map((s) => {
      const [server = s.label, id = ""] = s.label.split(" · ");
      const last = s.points.findLast((p) => p[1] != null)?.[0] ?? 0;
      return {
        group: s.group ?? s.key,
        server,
        id: id.slice(0, 7),
        running: last >= data.to - 2 * data.step
      };
    });

const chipClass = (on: boolean) =>
  cx(
    "inline-flex h-6.5 cursor-pointer items-center gap-1.5 rounded-md border px-2.5 text-xs font-medium whitespace-nowrap",
    on
      ? "border-chart-green bg-ok-soft"
      : "border-line bg-canvas hover:border-line-strong"
  );

export const ReplicaChips = ({
  data,
  pinned,
  focus,
  onPin,
  onPeek
}: {
  data: HistorySeries;
  pinned: string | null;
  focus: string | null;
  onPin: (group: string | null) => void;
  onPeek: (group: string | null) => void;
}) => (
  // biome-ignore lint/a11y/useSemanticElements: a row of toggles, not form fields, so not a fieldset
  <div
    role="group"
    aria-label="Replicas"
    className="flex flex-wrap items-center gap-1.5"
  >
    <button
      type="button"
      aria-pressed={pinned === null}
      onClick={() => onPin(null)}
      className={chipClass(pinned === null)}
    >
      All
    </button>
    {chipsOf(data).map((chip) => (
      <button
        key={chip.group}
        type="button"
        aria-pressed={pinned === chip.group}
        title={chip.running ? undefined : "Not running now"}
        onClick={() => onPin(pinned === chip.group ? null : chip.group)}
        onPointerEnter={() => onPeek(chip.group)}
        onPointerLeave={() => onPeek(null)}
        className={chipClass(pinned === chip.group)}
      >
        <span
          className={cx(
            "size-1.5 rounded-full",
            chip.running && (focus === null || focus === chip.group)
              ? "bg-chart-green"
              : "bg-ink-subtle"
          )}
          aria-hidden="true"
        />
        {chip.server}
        <span className="font-mono font-normal text-ink-muted">{chip.id}</span>
      </button>
    ))}
  </div>
);
