import { UnsavedGuard } from "@/components/unsaved-guard";
import type { ServiceDetail } from "@/lib/api/types";
import { can, useRole } from "@/lib/role";
import { pluralize } from "@/lib/text";
import { HowTheyReach } from "./how-they-reach";
import { useVariablesEditor } from "./use-variables-editor";
import { VariablesAlerts } from "./variables-alerts";
import { VariablesTable } from "./variables-table";
import { VariablesToolbar } from "./variables-toolbar";

type Service = ServiceDetail;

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
    shown,
    setShown,
    query,
    setQuery,
    rows,
    setRows,
    elsewhere,
    update,
    changed,
    listed,
    unsaved,
    submit,
    addRow
  } = useVariablesEditor(service, vars, readAt);
  // A Viewer sees the names; the server sends no values.
  const writes = can(useRole(), "member");

  return (
    <div className="flex flex-wrap items-start gap-6">
      <UnsavedGuard
        dirty={unsaved > 0}
        message={`Leave without saving ${pluralize(unsaved, "variable change")}?`}
      />
      <form
        onSubmit={writes ? submit : (e) => e.preventDefault()}
        className="flex min-w-0 flex-[999_1_600px] flex-col gap-3"
      >
        <VariablesToolbar
          query={query}
          onQuery={setQuery}
          onAdd={addRow}
          saving={save.isPending}
          writes={writes}
        />

        <VariablesAlerts
          error={state.error}
          listed={listed}
          elsewhere={elsewhere}
        />

        <VariablesTable
          service={service}
          writes={writes}
          rows={rows}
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
