import { ConfirmButton } from "@/components/confirm-button";
import { Icon } from "@/components/icon";
import { Button } from "@/components/ui/button";
import { Segmented, segmentClass } from "@/components/ui/segmented";
import { cx } from "@/lib/cx";
import type { Mode } from "./use-variables-editor";

export const VariablesToolbar = ({
  mode,
  query,
  onQuery,
  showAll,
  onShowAll,
  onPickMode,
  onAdd,
  dirty,
  onCancelRaw,
  saving
}: {
  mode: Mode;
  query: string;
  onQuery: (query: string) => void;
  showAll: boolean;
  onShowAll: () => void;
  onPickMode: (mode: Mode) => void;
  onAdd: () => void;
  dirty: boolean;
  onCancelRaw: () => void;
  saving: boolean;
}) => {
  return (
    <div className="flex flex-wrap items-center gap-2">
      <div
        className={cx(
          "relative max-w-80 flex-[1_1_220px]",
          mode === "raw" && "hidden"
        )}
      >
        <label htmlFor="var-search" className="sr-only">
          Filter by name
        </label>
        <Icon
          name="search"
          className="pointer-events-none absolute top-2 left-2.5 text-ink-muted"
        />
        <input
          id="var-search"
          type="search"
          placeholder="Filter by name"
          autoComplete="off"
          className="ps-8"
          value={query}
          onChange={(e) => onQuery(e.target.value)}
        />
      </div>
      <Button type="button" size="small" pressed={showAll} onClick={onShowAll}>
        Show values
      </Button>
      <Segmented role="group" aria-label="Editor">
        {(
          [
            ["table", "Table"],
            ["raw", "Raw .env"]
          ] as const
        ).map(([value, label]) => (
          <button
            key={value}
            type="button"
            aria-pressed={mode === value}
            onClick={() => onPickMode(value)}
            className={segmentClass()}
          >
            {label}
          </button>
        ))}
      </Segmented>
      <span className="ms-auto inline-flex gap-2">
        {mode === "table" && (
          <Button type="button" onClick={onAdd}>
            <Icon name="plus" />
            Add variable
          </Button>
        )}
        {mode === "raw" &&
          (dirty ? (
            <ConfirmButton
              message="Drop the raw .env changes?"
              detail="The table comes back as it was before these edits."
              confirmLabel="Drop changes"
              onConfirm={onCancelRaw}
            >
              Cancel
            </ConfirmButton>
          ) : (
            <Button type="button" onClick={onCancelRaw}>
              Cancel
            </Button>
          ))}
        <Button type="submit" variant="primary" disabled={saving}>
          Save variables
        </Button>
      </span>
    </div>
  );
};
