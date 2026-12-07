import { useState } from "react";
import { problemsOf, useAction } from "@/lib/api/action";
import type { components } from "@/lib/api/schema";
import { saveVariables } from "../changes";
import { formOf, varsOf } from "./env";
import { useVariableRows } from "./use-variable-rows";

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
  const [query, setQuery] = useState("");
  const { shown, setShown, rows, setRows, base, elsewhere, nextKey, update } =
    useVariableRows(vars, readAt);
  const changed = service.variables_changed;
  const listed = Object.entries(state.errors ?? {}).filter(
    ([key]) => !key.startsWith("vars.")
  );
  const mine = varsOf(rows);
  const unsaved = [
    ...new Set([...Object.keys(mine), ...Object.keys(base)])
  ].filter((name) => mine[name] !== base[name]).length;
  const submit = (event: React.FormEvent<HTMLFormElement>) => {
    event.preventDefault();
    save.mutate(formOf(rows));
  };
  const addRow = () =>
    setRows([...rows, { key: nextKey(), name: "", value: "" }]);

  return {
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
  };
};
