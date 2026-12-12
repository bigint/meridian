// tall: a value that has had a line break keeps its textarea while edited.
export interface Row {
  key: number;
  name: string;
  value: string;
  tall?: boolean;
}

export const formOf = (rows: Row[]): FormData => {
  const form = new FormData();
  for (const r of rows) {
    form.append("name", r.name);
    form.append("value", r.value);
  }
  return form;
};

export const rowsOf = (vars: Record<string, string>): Row[] => {
  const list = Object.entries(vars)
    .sort(([a], [b]) => a.localeCompare(b))
    .map(([name, value], key) => ({ key, name, value }));
  return list.length > 0 ? list : [{ key: 0, name: "", value: "" }];
};

export const varsOf = (rows: Row[]): Record<string, string> => {
  const vars: Record<string, string> = {};
  for (const r of rows) {
    if (r.name.trim() !== "") vars[r.name.trim()] = r.value;
  }
  return vars;
};

export const sameVars = (
  a: Record<string, string>,
  b: Record<string, string>
): boolean => {
  const names = Object.keys(a);
  return (
    names.length === Object.keys(b).length &&
    names.every((name) => Object.hasOwn(b, name) && a[name] === b[name])
  );
};
