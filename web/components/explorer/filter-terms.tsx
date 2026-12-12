import { Icon } from "@/components/icon";
import { Button } from "@/components/ui/button";
import { Chip } from "@/components/ui/chip";
import { shortId } from "@/lib/uuid";
import {
  type Filters,
  LEVELS,
  type Level,
  STATUSES,
  STREAMS,
  type Status,
  type Stream
} from "./filters";

const toggle = <T,>(list: readonly T[] | undefined, v: T): T[] =>
  list?.includes(v) ? list.filter((x) => x !== v) : [...(list ?? []), v];

interface Props {
  filters: Filters;
  set: (patch: Partial<Filters>) => void;
}

export const TermFilters = ({ filters, set }: Props) => {
  const { source } = filters;
  return (
    <>
      {source === "http" ? (
        // biome-ignore lint/a11y/useSemanticElements: a row of toggle buttons, not a form's fieldset
        <div className="inline-flex gap-1.5" role="group" aria-label="Status">
          {STATUSES.map((c: Status) => (
            <Chip
              key={c}
              pressed={filters.status?.includes(c) ?? false}
              onClick={() => set({ status: toggle(filters.status, c) })}
            >
              {c}
            </Chip>
          ))}
        </div>
      ) : (
        // biome-ignore lint/a11y/useSemanticElements: a row of toggle buttons, not a form's fieldset
        <div className="inline-flex gap-1.5" role="group" aria-label="Level">
          {LEVELS.map((l: Level) => (
            <Chip
              key={l}
              pressed={filters.levels?.includes(l) ?? false}
              onClick={() => set({ levels: toggle(filters.levels, l) })}
            >
              {l}
            </Chip>
          ))}
        </div>
      )}
      {source === "logs" && (
        <label className="flex items-center gap-2 text-xs font-medium text-ink-muted">
          Stream
          <select
            value={filters.stream ?? ""}
            onChange={(e) =>
              set({
                stream: (e.target.value || undefined) as Stream | undefined
              })
            }
          >
            <option value="">Both</option>
            {STREAMS.map((s) => (
              <option key={s} value={s}>
                {s}
              </option>
            ))}
          </select>
        </label>
      )}
    </>
  );
};

export const ScopeButton = ({ filters, set }: Props) =>
  (filters.deployment || filters.server || filters.replica) && (
    <Button
      type="button"
      variant="plain"
      size="small"
      onClick={() =>
        set({
          deployment: undefined,
          server: undefined,
          replica: undefined
        })
      }
    >
      <Icon name="close" size={14} />
      {[
        filters.deployment && `Deployment #${shortId(filters.deployment)}`,
        filters.server && `Server ${filters.server}`,
        filters.replica && `Container ${filters.replica.slice(0, 12)}`
      ]
        .filter(Boolean)
        .join(" · ")}
    </Button>
  );
