import { useState } from "react";
import { Segmented, segmentClass } from "@/components/ui/segmented";
import { ScopeButton, TermFilters } from "./filter-terms";
import type { Filters, Source } from "./filters";
import type { RangeKey } from "./model";
import { RangeRow } from "./range-row";

const SOURCE_LABEL: Record<Source, string> = {
  logs: "Logs",
  http: "HTTP"
};

export const FilterBar = ({
  filters,
  onFilters,
  services,
  range,
  onRange,
  custom,
  spanText,
  following,
  onLive
}: {
  filters: Filters;
  onFilters: (next: Filters) => void;
  services: { id: string; name: string }[];
  range: RangeKey;
  onRange: (key: RangeKey) => void;
  custom: { from: number; to: number } | null;
  spanText: string;
  following: boolean;
  onLive: () => void;
}) => {
  const { source } = filters;
  const set = (patch: Partial<Filters>) => onFilters({ ...filters, ...patch });
  const search = filters.search ?? "";
  const [draft, setDraft] = useState(search);
  const [draftFor, setDraftFor] = useState(search);
  if (draftFor !== search) {
    setDraftFor(search);
    setDraft(search);
  }
  const commit = () => {
    if (draft.trim() !== search) set({ search: draft.trim() || undefined });
  };
  return (
    <div
      className="flex flex-col gap-2.5 rounded-card border border-line bg-surface p-3"
      data-dense=""
    >
      <div className="flex flex-wrap items-center gap-2.5">
        <Segmented role="group" aria-label="Source">
          {(Object.keys(SOURCE_LABEL) as Source[]).map((s) => (
            <button
              key={s}
              type="button"
              aria-pressed={s === source}
              onClick={() =>
                s !== source &&
                onFilters({ source: s, service: filters.service, search })
              }
              className={segmentClass()}
            >
              {SOURCE_LABEL[s]}
            </button>
          ))}
        </Segmented>
        <label className="flex items-center gap-2 text-xs font-medium text-ink-muted">
          Service
          <select
            value={filters.service ?? ""}
            onChange={(e) =>
              set({
                service: e.target.value || undefined
              })
            }
          >
            <option value="">All services</option>
            {services.map((s) => (
              <option key={s.id} value={s.id}>
                {s.name}
              </option>
            ))}
          </select>
        </label>
        <TermFilters filters={filters} set={set} />
        <ScopeButton filters={filters} set={set} />
        <input
          type="search"
          aria-label={source === "http" ? "Search paths" : "Search messages"}
          autoComplete="off"
          className="ms-auto w-64"
          placeholder={
            source === "http" ? "Path contains…" : "Message contains…"
          }
          value={draft}
          onChange={(e) => setDraft(e.target.value)}
          onBlur={commit}
          onKeyDown={(e) => {
            if (e.key === "Enter") commit();
          }}
        />
      </div>
      <RangeRow
        range={range}
        onRange={onRange}
        custom={custom}
        spanText={spanText}
        following={following}
        onLive={onLive}
      />
    </div>
  );
};
