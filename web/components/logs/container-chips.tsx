import { chipClass } from "@/components/ui/chip";
import type { Origin } from "./model";

// A toggle for each container the lines come from (and each server whose
// stored lines no container streams now), with a note on what is shown at
// the far end. Turned off, its lines are hidden.
export const ContainerChips = ({
  origins,
  hidden,
  onToggle,
  note
}: {
  origins: readonly Origin[];
  // The keys of the origins turned off.
  hidden: ReadonlySet<string>;
  onToggle: (key: string) => void;
  note: string;
}) => {
  return (
    <div className="flex flex-wrap items-center gap-2">
      <span className="text-xs font-medium text-ink-muted">Containers</span>
      {origins.map((origin) => {
        const on = ` on ${origin.server}`;
        const own = origin.title.endsWith(on)
          ? origin.title.slice(0, -on.length)
          : null;
        return (
          <button
            key={origin.key}
            type="button"
            className={chipClass(true)}
            aria-pressed={!hidden.has(origin.key)}
            data-logs=""
            data-tooltip={origin.title}
            onClick={() => onToggle(origin.key)}
          >
            <span
              className="rounded-sm bg-(--tone)/14 px-1.25 font-mono text-xs text-(--tone)"
              data-tone={origin.tone}
            >
              {origin.label}
            </span>
            {own ? (
              <>
                <span className="font-mono text-xs">{own}</span>
                <span className="text-ink-faint">on {origin.server}</span>
              </>
            ) : (
              <span className="text-ink-faint">stored lines only</span>
            )}
          </button>
        );
      })}
      <span className="ms-auto text-xs text-ink-muted">{note}</span>
    </div>
  );
};
