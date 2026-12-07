import { UnsavedGuard } from "@/components/unsaved-guard";
import type { components } from "@/lib/api/schema";
import { pluralize } from "@/lib/text";
import { HowTheyReach } from "./how-they-reach";
import { RawEditor } from "./raw-editor";
import { useVariablesEditor } from "./use-variables-editor";
import { VariablesAlerts } from "./variables-alerts";
import { VariablesTable } from "./variables-table";
import { VariablesToolbar } from "./variables-toolbar";

type Service = components["schemas"]["ServiceDetail"];

export const Variables = ({
  service,
  vars,
  readAt
}: {
  service: Service;
  vars: Record<string, string>;
  // A newer read re-seeds an untouched editor, or over edits says they changed.
  readAt: number;
}) => {
  const {
    save,
    state,
    showAll,
    shown,
    setShown,
    mode,
    raw,
    setRaw,
    query,
    setQuery,
    rawErrors,
    setRawErrors,
    rows,
    setRows,
    elsewhere,
    update,
    changed,
    listed,
    pickMode,
    dirty,
    unsaved,
    cancelRaw,
    submit,
    toggleShowAll,
    addRow
  } = useVariablesEditor(service, vars, readAt);

  return (
    <div className="flex flex-wrap items-start gap-6">
      <UnsavedGuard
        dirty={unsaved > 0 || dirty}
        message={
          unsaved > 0
            ? `Leave without saving ${pluralize(unsaved, "variable change")}?`
            : "Leave without saving the raw .env changes?"
        }
      />
      <form
        onSubmit={submit}
        className="flex min-w-0 flex-[999_1_600px] flex-col gap-3"
      >
        <VariablesToolbar
          mode={mode}
          query={query}
          onQuery={setQuery}
          showAll={showAll}
          onShowAll={toggleShowAll}
          onPickMode={pickMode}
          onAdd={addRow}
          dirty={dirty}
          onCancelRaw={cancelRaw}
          saving={save.isPending}
        />

        <VariablesAlerts
          error={state.error}
          rawErrors={rawErrors}
          listed={listed}
          elsewhere={elsewhere}
          onCancelRaw={cancelRaw}
        />

        {mode === "table" ? (
          <VariablesTable
            rows={rows}
            showAll={showAll}
            shown={shown}
            query={query}
            changed={changed}
            errors={state.errors}
            onToggle={(key) => {
              const next = new Set(shown);
              if (next.has(key)) next.delete(key);
              else next.add(key);
              setShown(next);
            }}
            onChange={update}
            onRemove={(key) => setRows(rows.filter((r) => r.key !== key))}
            onClearQuery={() => setQuery("")}
          />
        ) : (
          <RawEditor
            rows={rows}
            showAll={showAll}
            raw={raw}
            onChange={(text) => {
              setRaw(text);
              setRawErrors([]);
            }}
          />
        )}
      </form>

      <aside
        className="flex min-w-0 flex-[1_1_280px] flex-col gap-4"
        aria-label="About variables"
      >
        <HowTheyReach service={service} changed={changed} />
      </aside>
    </div>
  );
};
