import { useState } from "react";
import { type Row, rowsOf, sameVars, varsOf } from "./env";

export const useVariableRows = (
  vars: Record<string, string>,
  readAt: number,
  mode: "table" | "raw"
) => {
  const [shown, setShown] = useState<Set<number>>(() => new Set());
  const [rows, setRows] = useState<Row[]>(() => rowsOf(vars));
  const [base, setBase] = useState(vars);
  const [seenAt, setSeenAt] = useState(readAt);
  const [elsewhere, setElsewhere] = useState(false);
  if (readAt !== seenAt) {
    setSeenAt(readAt);
    const mine = varsOf(rows);
    if (sameVars(mine, vars)) {
      setBase(vars);
      setElsewhere(false);
    } else if (mode === "table" && sameVars(mine, base)) {
      setRows(rowsOf(vars));
      setShown(new Set());
      setBase(vars);
    } else if (!sameVars(vars, base)) {
      setElsewhere(true);
    }
  }
  const nextKey = () => Math.max(-1, ...rows.map((r) => r.key)) + 1;
  const update = (key: number, change: Partial<Row>) =>
    setRows(
      rows.map((r) =>
        r.key === key
          ? {
              ...r,
              ...change,
              tall: r.tall || r.value.includes("\n") || undefined
            }
          : r
      )
    );
  return {
    shown,
    setShown,
    rows,
    setRows,
    base,
    elsewhere,
    nextKey,
    update
  };
};
