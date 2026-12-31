// tall: a value that has had a line break keeps its textarea while edited.
export type Row = {
  key: number;
  name: string;
  value: string;
  tall?: boolean;
};

export type Vars = Record<string, string>;

export const rowsOf = (vars: Vars): Row[] => {
  const list = Object.entries(vars)
    .sort(([a], [b]) => a.localeCompare(b))
    .map(([name, value], key) => ({ key, name, value }));
  return list.length > 0 ? list : [{ key: 0, name: "", value: "" }];
};

export const varsOf = (rows: Row[]): Vars => {
  const vars: Vars = {};
  for (const r of rows) {
    if (r.name.trim() !== "") vars[r.name.trim()] = r.value;
  }
  return vars;
};

const sameVars = (a: Vars, b: Vars): boolean => {
  const names = Object.keys(a);
  return (
    names.length === Object.keys(b).length &&
    names.every((name) => Object.hasOwn(b, name) && a[name] === b[name])
  );
};

// One read of the saved variables, with the version a save must send back.
export type Read = { vars: Vars; version: string };

export type Edit = {
  rows: Row[];
  // What the rows started from.
  base: Vars;
  version: string;
  // What was saved elsewhere since, until it is brought in.
  latest: Read | null;
};

export const nextKey = (rows: Row[]): number =>
  Math.max(-1, ...rows.map((r) => r.key)) + 1;

const nameless = (row: Row): boolean =>
  row.name.trim() === "" && row.value !== "";

// By row key. A save would drop these: a value with no name, and all but one row of a name.
export const problemsIn = (rows: Row[]): Map<number, string> => {
  const uses = new Map<string, number>();
  for (const r of rows) {
    const name = r.name.trim();
    uses.set(name, (uses.get(name) ?? 0) + 1);
  }
  const problems = new Map<number, string>();
  for (const r of rows) {
    if (nameless(r)) problems.set(r.key, "needs a name");
    else if (r.name.trim() !== "" && (uses.get(r.name.trim()) ?? 0) > 1)
      problems.set(r.key, "is here more than once");
  }
  return problems;
};

const changedIn = (from: Vars, to: Vars): string[] =>
  [...new Set([...Object.keys(from), ...Object.keys(to)])].filter(
    (name) => from[name] !== to[name]
  );

export const unsavedIn = (rows: Row[], base: Vars): number =>
  changedIn(base, varsOf(rows)).length + rows.filter(nameless).length;

// An untouched editor takes what was read; edits keep the version they were made on.
export const reread = (edit: Edit, read: Read): Edit => {
  const taken = { base: read.vars, version: read.version, latest: null };
  if (unsavedIn(edit.rows, read.vars) === 0) return { ...edit, ...taken };
  if (unsavedIn(edit.rows, edit.base) === 0)
    return { rows: rowsOf(read.vars), ...taken };
  if (sameVars(read.vars, edit.base)) return { ...edit, ...taken };
  return { ...edit, latest: read };
};

// Changed here and elsewhere, to different values.
export const clashesIn = ({ rows, base, latest }: Edit): string[] => {
  if (!latest) return [];
  const mine = varsOf(rows);
  const theirs = new Set(changedIn(base, latest.vars));
  return changedIn(base, mine).filter(
    (name) => theirs.has(name) && mine[name] !== latest.vars[name]
  );
};

// Puts what was saved elsewhere under the edits: only a variable not changed here takes it.
export const bringIn = (edit: Edit): Edit => {
  const { base, latest } = edit;
  if (!latest) return edit;
  const mine = new Set(changedIn(base, varsOf(edit.rows)));
  let rows = edit.rows;
  for (const name of changedIn(base, latest.vars)) {
    if (mine.has(name)) continue;
    const value = Object.hasOwn(latest.vars, name) ? latest.vars[name] : null;
    if (value == null) {
      rows = rows.filter((r) => r.name.trim() !== name);
    } else if (rows.some((r) => r.name.trim() === name)) {
      rows = rows.map((r) => (r.name.trim() === name ? { ...r, value } : r));
    } else {
      rows = [...rows, { key: nextKey(rows), name, value }];
    }
  }
  return { rows, base: latest.vars, version: latest.version, latest: null };
};
