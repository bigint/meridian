"use client";

import { Icon, type IconName } from "@/components/icon";
import { Chip } from "@/components/ui/chip";
import { CHIPS, SUGGESTIONS } from "./model";
import { isSource, type Source } from "./mql";

const CHIP_ICON: Record<Source, IconName> = {
  logs: "logs",
  build_logs: "build",
  http: "globe"
};

// The sources as chips, the one the query reads pressed, then the
// suggestions for it. Each runs its query.
export const SourceChips = ({
  query,
  source,
  onQuery
}: {
  // The query that ran, and the source it names (shape(query).source).
  query: string;
  source: string;
  onQuery: (query: string) => void;
}) => {
  return (
    <div className="flex flex-wrap items-center gap-2">
      {/* biome-ignore lint/a11y/useSemanticElements: a row of toggle buttons, not a form's fieldset */}
      <div className="inline-flex gap-1.5" role="group" aria-label="Source">
        {CHIPS.map((c) => (
          <Chip
            key={c.source}
            pressed={source === c.source}
            onClick={() => onQuery(c.query)}
          >
            <span className="inline-flex items-center gap-1.5">
              <Icon name={CHIP_ICON[c.source]} size={14} />
              {c.label}
            </span>
          </Chip>
        ))}
      </div>
      <span aria-hidden="true" className="mx-1 h-5 w-px bg-line" />
      <span className="text-xs text-ink-muted">Try</span>
      {(isSource(source) ? SUGGESTIONS[source] : []).map((s) => (
        <button
          key={s.query}
          type="button"
          aria-pressed={query.trim() === s.query}
          onClick={() => onQuery(s.query)}
          className="inline-flex h-7 cursor-pointer items-center rounded-md border border-transparent bg-transparent px-2.5 text-control font-medium text-ink-muted hover:bg-raised hover:text-ink aria-pressed:border-line-strong aria-pressed:text-ink"
        >
          {s.label}
        </button>
      ))}
    </div>
  );
};
