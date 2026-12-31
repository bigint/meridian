import { useState } from "react";
import {
  bringIn,
  type Edit,
  nextKey,
  type Read,
  type Row,
  reread,
  rowsOf,
  type Vars
} from "./env";

export const useVariableRows = (read: Read, readAt: number) => {
  const [shown, setShown] = useState<Set<number>>(() => new Set());
  const start = (from: Read): Edit => ({
    rows: rowsOf(from.vars),
    base: from.vars,
    version: from.version,
    latest: null
  });
  const [edit, setEdit] = useState<Edit>(() => start(read));
  const [seenAt, setSeenAt] = useState(readAt);
  if (readAt !== seenAt) {
    setSeenAt(readAt);
    const next = reread(edit, read);
    // New rows reuse the old keys, so no value stays shown under another's.
    if (next.rows !== edit.rows) setShown(new Set());
    setEdit(next);
  }
  const setRows = (change: (rows: Row[]) => Row[]) =>
    setEdit((e) => ({ ...e, rows: change(e.rows) }));
  return {
    edit,
    shown,
    setShown,
    add: () =>
      setRows((rows) => [...rows, { key: nextKey(rows), name: "", value: "" }]),
    remove: (key: number) =>
      setRows((rows) => rows.filter((r) => r.key !== key)),
    update: (key: number, change: Partial<Row>) =>
      setRows((rows) =>
        rows.map((r) =>
          r.key === key
            ? {
                ...r,
                ...change,
                tall: r.tall || r.value.includes("\n") || undefined
              }
            : r
        )
      ),
    // The next read is of this save, so it isn't a change made elsewhere.
    saved: (vars: Vars) => setEdit((e) => ({ ...e, base: vars, latest: null })),
    bringIn: () => setEdit(bringIn),
    startOver: () => {
      setShown(new Set());
      setEdit((e) => (e.latest ? start(e.latest) : e));
    }
  };
};
