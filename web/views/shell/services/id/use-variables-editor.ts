import { useQueryClient } from "@tanstack/react-query";
import { useState } from "react";
import { problemsOf, useAction } from "@/lib/api/action";
import { isStatus } from "@/lib/api/client";
import { queries } from "@/lib/api/queries";
import type { ServiceDetail } from "@/lib/api/types";
import { saveVariables } from "../changes";
import { clashesIn, problemsIn, type Read, unsavedIn, varsOf } from "./env";
import { useVariableRows } from "./use-variable-rows";

export const useVariablesEditor = (
  service: ServiceDetail,
  read: Read,
  readAt: number
) => {
  const client = useQueryClient();
  const { edit, saved, ...editor } = useVariableRows(read, readAt);
  const save = useAction({
    run: ({ vars, version }: Read) => saveVariables(service.id, vars, version),
    done: (_, { vars }) => {
      saved(vars);
      return { notice: "Variables saved. Deploy the changes to apply them." };
    }
  });
  const conflict = isStatus(save.error, 409);
  const state = conflict ? {} : problemsOf(save.error);
  const [query, setQuery] = useState("");
  const listed = Object.entries(state.errors ?? {}).filter(
    ([key]) => !key.startsWith("vars.")
  );
  // Marked from the first save they stop, then until each is fixed.
  const [checked, setChecked] = useState(false);
  const problems = problemsIn(edit.rows);
  const submit = (event: React.FormEvent<HTMLFormElement>) => {
    event.preventDefault();
    setChecked(problems.size > 0);
    if (problems.size > 0) {
      // The filter may hide a marked row.
      setQuery("");
      return;
    }
    save.mutate(
      { vars: varsOf(edit.rows), version: edit.version },
      {
        // What changed elsewhere, to bring in; sending it again is the user's to ask for.
        onError: (error) => {
          if (isStatus(error, 409))
            void client.invalidateQueries({
              queryKey: queries.variables(service.id).queryKey
            });
        }
      }
    );
  };

  return {
    ...editor,
    save,
    state,
    query,
    setQuery,
    rows: edit.rows,
    problems: checked ? problems : new Map<number, string>(),
    // Refused: more was saved since these rows were read, whether or not it's read yet.
    conflict,
    elsewhere: edit.latest != null,
    clashes: clashesIn(edit),
    bringIn: () => {
      save.reset();
      editor.bringIn();
    },
    startOver: () => {
      save.reset();
      editor.startOver();
    },
    listed,
    unsaved: unsavedIn(edit.rows, edit.base),
    submit
  };
};
