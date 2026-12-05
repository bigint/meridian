"use client";

import { useState } from "react";
import { Icon } from "@/components/icon";
import { Button } from "@/components/ui/button";
import { Chip } from "@/components/ui/chip";
import { Segmented, segmentClass } from "@/components/ui/segmented";
import { shortId } from "@/lib/uuid";
import {
  type Filters,
  LEVELS,
  type Level,
  type Source,
  STATUSES,
  STREAMS,
  type Status,
  type Stream
} from "./filters";
import { fromInput, RANGES, type RangeKey, toInput } from "./model";
import { writeView } from "./use-view";

const SOURCE_LABEL: Record<Source, string> = {
  logs: "Logs",
  build_logs: "Build logs",
  http: "HTTP"
};

// Adds `v` to `list`, or takes it out.
const toggle = <T,>(list: readonly T[] | undefined, v: T): T[] =>
  list?.includes(v) ? list.filter((x) => x !== v) : [...(list ?? []), v];

// The filter bar: the source, a service, levels or status classes, the
// stream, and a search; then the range, the span it reads, and Live. Every
// change runs at once; the search runs on Enter or when the field is left.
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
  // The custom range's ends, when it is one.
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
    // data-dense: its fields take the bar's height, level with the buttons.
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
              // Another source keeps the service and the search only.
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
        {(filters.deployment || filters.server || filters.replica) && (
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
              filters.deployment &&
                `Deployment #${shortId(filters.deployment)}`,
              filters.server && `Server ${filters.server}`,
              filters.replica && `Container ${filters.replica.slice(0, 12)}`
            ]
              .filter(Boolean)
              .join(" · ")}
          </Button>
        )}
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
      <div className="flex flex-wrap items-center gap-2.5">
        <Segmented role="group" aria-label="Time range">
          {RANGES.map((r) => (
            <button
              key={r.key}
              type="button"
              aria-pressed={r.key === range}
              onClick={() => onRange(r.key)}
              className={segmentClass()}
            >
              {r.label}
            </button>
          ))}
        </Segmented>
        {custom && <CustomRange from={custom.from} to={custom.to} />}
        <span className="text-xs text-ink-muted">{spanText}</span>
        <Button
          type="button"
          pressed={following}
          onClick={onLive}
          disabled={range === "custom"}
          title={
            range === "custom"
              ? "Live follows a range that ends now"
              : undefined
          }
          className="ms-auto"
        >
          <Icon name={following ? "pause" : "play"} />
          Live
        </Button>
      </div>
    </div>
  );
};

// From and to for a custom range, in UTC. A complete, ordered pair moves
// the URL when a field is left or Enter is pressed; Back or another range
// puts the fields back.
const CustomRange = ({ from, to }: { from: number; to: number }) => {
  const shown = { from: toInput(from), to: toInput(to) };
  const [fields, setFields] = useState(shown);
  const [fieldsFor, setFieldsFor] = useState(shown);
  if (fieldsFor.from !== shown.from || fieldsFor.to !== shown.to) {
    setFieldsFor(shown);
    setFields(shown);
  }
  const commit = () => {
    const a = fromInput(fields.from);
    const b = fromInput(fields.to);
    if (a !== null && b !== null && a < b && (a !== from || b !== to))
      writeView({ range: "custom", from: a, to: b }, false);
  };
  const keyDown = (e: React.KeyboardEvent) => {
    if (e.key === "Enter") commit();
  };
  return (
    <div className="inline-flex items-center gap-1.5">
      <label htmlFor="obs-from" className="text-xs text-ink-muted">
        From
      </label>
      <input
        id="obs-from"
        type="datetime-local"
        value={fields.from}
        onChange={(e) => setFields({ ...fields, from: e.target.value })}
        onBlur={commit}
        onKeyDown={keyDown}
        className="h-8 w-48 text-control"
      />
      <label htmlFor="obs-to" className="text-xs text-ink-muted">
        to
      </label>
      <input
        id="obs-to"
        type="datetime-local"
        value={fields.to}
        onChange={(e) => setFields({ ...fields, to: e.target.value })}
        onBlur={commit}
        onKeyDown={keyDown}
        className="h-8 w-48 text-control"
      />
    </div>
  );
};
