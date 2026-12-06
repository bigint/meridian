// The Variables tab's rows and the .env text they read from and write to.

// tall marks a row whose value has had a line break: it keeps its
// textarea while edited, even when the breaks are taken out.
export type Row = { key: number; name: string; value: string; tall?: boolean };

// What a hidden value shows as in the raw .env.
export const MASK = "••••••••";

// A value as it is written in the .env text. A plain value is written as
// it is. One with a line break, a quote at the start, spaces at either end
// or a " #" that would read as a comment is put in double quotes, with \\,
// \" and line breaks escaped, so the text reads back to the same value and
// keeps one variable a line.
const envValue = (value: string): string => {
  if (
    !/[\n\r]/.test(value) &&
    value === value.trim() &&
    !/^["']/.test(value) &&
    !/\s#/.test(value)
  ) {
    return value;
  }
  const escaped = value
    .replace(/\\/g, "\\\\")
    .replace(/"/g, '\\"')
    .replace(/\n/g, "\\n")
    .replace(/\r/g, "\\r");
  return `"${escaped}"`;
};

// The rows as a .env file: one NAME=value a line.
export const toEnv = (rows: Row[]): string => {
  return rows
    .filter((r) => r.name.trim() !== "")
    .map((r) => `${r.name}=${envValue(r.value)}`)
    .join("\n");
};

// What a double-quoted value means: \n, \r and \t are line breaks and a
// tab, \\ and \" a backslash and a quote; any other backslash stays.
const unquoted = (text: string): string => {
  return text.replace(/\\([nrt"\\])/g, (_, c: string) =>
    c === "n" ? "\n" : c === "r" ? "\r" : c === "t" ? "\t" : c
  );
};

// Where the quote that opens text closes: the index of the closing quote
// in text (which starts just after the opening one), or -1.
const closing = (text: string, quote: string): number => {
  for (let i = 0; i < text.length; i++) {
    if (quote === '"' && text[i] === "\\") i++;
    else if (text[i] === quote) return i;
  }
  return -1;
};

export type Parsed = {
  rows: Row[];
  // Lines with no =, by number.
  bare: number[];
  // Other problems, in words.
  problems: string[];
};

// A .env file as rows: one NAME=value a line. Blank lines and lines
// starting with # are ignored, and so is a # after a space in a value that
// isn't quoted, as most .env readers do. A value in double quotes reads \n,
// \" and \\ escapes; one in single quotes is taken as it is. Either may run
// over several lines until its closing quote, so a pasted key reads as one
// value. Windows line ends read as plain ones. A line with no = is not a
// variable: it is refused rather than set an empty one.
export const fromEnv = (text: string): Parsed => {
  const lines = text.split(/\r?\n/);
  const out: Parsed = { rows: [], bare: [], problems: [] };
  for (let i = 0; i < lines.length; i++) {
    const raw = lines[i] ?? "";
    const line = raw.trim();
    if (line === "" || line.startsWith("#")) continue;
    const at = raw.indexOf("=");
    if (at < 0) {
      out.bare.push(i + 1);
      continue;
    }
    const name = raw
      .slice(0, at)
      .replace(/^\s*export\s+/, "")
      .trim();
    let value = raw.slice(at + 1).trim();
    const quote = value[0];
    if (quote === '"' || quote === "'") {
      const first = i;
      let body = raw
        .slice(at + 1)
        .trimStart()
        .slice(1);
      let end = closing(body, quote);
      while (end < 0 && i + 1 < lines.length) {
        i++;
        body += `\n${lines[i] ?? ""}`;
        end = closing(body, quote);
      }
      if (end < 0) {
        out.problems.push(
          `The quote that opens ${name || "a value"} on line ${first + 1} is never closed.`
        );
        break;
      }
      const rest = body.slice(end + 1).trim();
      if (rest !== "" && !rest.startsWith("#")) {
        out.problems.push(
          `Line ${i + 1} has text after the closing quote of ${name || "a value"}.`
        );
        continue;
      }
      value = body.slice(0, end);
      if (quote === '"') value = unquoted(value);
    } else {
      value = value.replace(/\s#.*$/, "");
    }
    out.rows.push({ key: out.rows.length, name, value });
  }
  return out;
};

// What is wrong with the raw text, said in words. Lines with no = are
// named by number only: a stray line may be a value pasted on its own.
export const problemsIn = ({ bare, problems }: Parsed): string[] => {
  const said = [...problems];
  if (bare.length > 0) {
    const list =
      bare.length > 6
        ? `${bare.slice(0, 6).join(", ")} and ${bare.length - 6} more`
        : bare.join(", ");
    said.unshift(
      `${bare.length === 1 ? "Line" : "Lines"} ${list} ${bare.length === 1 ? "has" : "have"} no =.`
    );
  }
  return said;
};

// What a save sends: the rows as name and value fields.
export const formOf = (rows: Row[]): FormData => {
  const form = new FormData();
  for (const r of rows) {
    form.append("name", r.name);
    form.append("value", r.value);
  }
  return form;
};

// rowsOf is the editor's rows for saved variables, by name, or one empty
// row to start from when there are none.
export const rowsOf = (vars: Record<string, string>): Row[] => {
  const list = Object.entries(vars)
    .sort(([a], [b]) => a.localeCompare(b))
    .map(([name, value], key) => ({ key, name, value }));
  return list.length > 0 ? list : [{ key: 0, name: "", value: "" }];
};

// varsOf is what saving the rows would store: a named row's value under
// its trimmed name (saveVariables in ../changes reads them the same way).
export const varsOf = (rows: Row[]): Record<string, string> => {
  const vars: Record<string, string> = {};
  for (const r of rows) {
    if (r.name.trim() !== "") vars[r.name.trim()] = r.value;
  }
  return vars;
};

// sameVars says whether two sets of variables hold the same names and
// values.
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
