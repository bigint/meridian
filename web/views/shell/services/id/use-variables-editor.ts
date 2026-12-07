import { useState } from "react";
import { problemsOf, useAction } from "@/lib/api/action";
import type { components } from "@/lib/api/schema";
import { saveVariables } from "../changes";
import { formOf, fromEnv, problemsIn, type Row, toEnv, varsOf } from "./env";
import { useVariableRows } from "./use-variable-rows";

export type Mode = "table" | "raw";

export const useVariablesEditor = (
  service: components["schemas"]["ServiceDetail"],
  vars: Record<string, string>,
  readAt: number
) => {
  const save = useAction({
    run: (form: FormData) => saveVariables(service.id, form),
    done: () => ({
      notice: "Variables saved. Deploy the changes to apply them."
    })
  });
  const state = problemsOf(save.error);
  const [showAll, setShowAll] = useState(false);
  const [mode, setMode] = useState<Mode>("table");
  const [raw, setRaw] = useState("");
  const [before, setBefore] = useState<Row[] | null>(null);
  const [query, setQuery] = useState("");
  const [rawErrors, setRawErrors] = useState<string[]>([]);
  const { shown, setShown, rows, setRows, base, elsewhere, nextKey, update } =
    useVariableRows(vars, readAt, mode);
  const changed = service.variables_changed;
  // The raw editor has no rows, so name errors are listed above it.
  const listed = Object.entries(state.errors ?? {}).filter(
    ([key]) => mode === "raw" || !key.startsWith("vars.")
  );

  const takeRaw = (): Row[] | null => {
    const parsed = fromEnv(raw);
    const wrong = problemsIn(parsed);
    if (wrong.length > 0) {
      setRawErrors(wrong);
      return null;
    }
    setRawErrors([]);
    setShown(new Set());
    setRows(
      parsed.rows.length > 0 ? parsed.rows : [{ key: 0, name: "", value: "" }]
    );
    return parsed.rows;
  };
  const pickMode = (next: Mode) => {
    if (next === mode) return;
    if (next === "raw") {
      setRaw(toEnv(rows));
      setBefore(rows);
    } else if (showAll && takeRaw() == null) return;
    setMode(next);
  };
  const dirty =
    mode === "raw" &&
    before != null &&
    (showAll ? raw : toEnv(rows)) !== toEnv(before);
  const mine = varsOf(mode === "raw" && showAll ? fromEnv(raw).rows : rows);
  const unsaved = [
    ...new Set([...Object.keys(mine), ...Object.keys(base)])
  ].filter((name) => mine[name] !== base[name]).length;
  const cancelRaw = () => {
    if (before) setRows(before);
    setShown(new Set());
    setRawErrors([]);
    setBefore(null);
    setMode("table");
  };
  const submit = (event: React.FormEvent<HTMLFormElement>) => {
    event.preventDefault();
    const list = mode === "raw" && showAll ? takeRaw() : rows;
    if (list == null) return;
    // After a save, Cancel no longer puts back the values from before it.
    save.mutate(formOf(list), {
      onSuccess: () => setBefore((was) => (was == null ? was : list))
    });
  };
  const toggleShowAll = () => {
    if (mode === "raw") {
      if (showAll) {
        if (takeRaw() == null) return;
      } else setRaw(toEnv(rows));
    }
    setShowAll(!showAll);
  };
  const addRow = () =>
    setRows([...rows, { key: nextKey(), name: "", value: "" }]);

  return {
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
  };
};
