// tall: a value that has had a line break keeps its textarea while edited.
export type Row = { key: number; name: string; value: string; tall?: boolean };

export const MASK = "••••••••";

// Quote values that wouldn't read back as they are (line breaks, edge spaces, a leading quote, " #").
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

export const toEnv = (rows: Row[]): string => {
  return rows
    .filter((r) => r.name.trim() !== "")
    .map((r) => `${r.name}=${envValue(r.value)}`)
    .join("\n");
};

const unquoted = (text: string): string => {
  return text.replace(/\\([nrt"\\])/g, (_, c: string) =>
    c === "n" ? "\n" : c === "r" ? "\r" : c === "t" ? "\t" : c
  );
};

const closing = (text: string, quote: string): number => {
  for (let i = 0; i < text.length; i++) {
    if (quote === '"' && text[i] === "\\") i++;
    else if (text[i] === quote) return i;
  }
  return -1;
};

export type Parsed = {
  rows: Row[];
  bare: number[];
  problems: string[];
};

// As most .env readers do; a line with no = is refused rather than set empty.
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

// Lines with no = are named by number only: a stray line may be a pasted value.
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
