// The explorer's side of MQL (server/internal/mql): enough of its lexer to
// colour a query, find its source, filter and search words, and add a term
// to it. The server parses and checks every query; nothing here decides
// what a query means.

export type Source = "logs" | "build_logs" | "http";
export const SOURCES: Source[] = ["logs", "build_logs", "http"];
const NOT_YET = ["spans", "traces", "dns", "flows", "metric"];

export const isSource = (word: string): word is Source =>
  (SOURCES as string[]).includes(word);

type Kind =
  | "space"
  | "word"
  | "string"
  | "lbrace"
  | "rbrace"
  | "lparen"
  | "rparen"
  | "comma"
  | "pipe"
  | "op"
  | "other";

export type Token = { kind: Kind; text: string; start: number; end: number };

// Longest first, as the server reads them.
const OPS = ["!=", "=~", "!~", ">=", "<=", "=", ">", "<"];
const SPACE = /\s/;

function stops(c: string, inBraces: boolean): boolean {
  if (SPACE.test(c) || '{}"|'.includes(c)) return true;
  return inBraces && "(),=!<>~".includes(c);
}

// tokens splits a query the way the server's lexer does, spaces included and
// never failing: an unclosed quote runs to the end, a stray character is
// "other". The tokens cover the whole text, end to end.
export function tokens(src: string): Token[] {
  const out: Token[] = [];
  let depth = 0;
  let i = 0;
  const push = (kind: Kind, end: number) => {
    out.push({ kind, text: src.slice(i, end), start: i, end });
    i = end;
  };
  while (i < src.length) {
    const c = src.charAt(i);
    if (SPACE.test(c)) {
      let j = i;
      while (j < src.length && SPACE.test(src.charAt(j))) j++;
      push("space", j);
      continue;
    }
    if (c === "{") {
      depth++;
      push("lbrace", i + 1);
      continue;
    }
    if (c === "}") {
      depth = Math.max(depth - 1, 0);
      push("rbrace", i + 1);
      continue;
    }
    if (c === "|") {
      push("pipe", i + 1);
      continue;
    }
    if (c === '"') {
      let j = i + 1;
      while (j < src.length && src.charAt(j) !== '"') {
        const next = src.charAt(j + 1);
        j += src.charAt(j) === "\\" && (next === '"' || next === "\\") ? 2 : 1;
      }
      push("string", Math.min(j + 1, src.length));
      continue;
    }
    if (depth > 0) {
      if (c === "(") {
        push("lparen", i + 1);
        continue;
      }
      if (c === ")") {
        push("rparen", i + 1);
        continue;
      }
      if (c === ",") {
        push("comma", i + 1);
        continue;
      }
      const op = OPS.find((o) => src.startsWith(o, i));
      if (op) {
        push("op", i + op.length);
        continue;
      }
      if (c === "!" || c === "~") {
        push("other", i + 1);
        continue;
      }
    }
    let j = i;
    while (j < src.length && !stops(src.charAt(j), depth > 0)) j++;
    push("word", j);
  }
  return out;
}

const solid = (list: Token[]) => list.filter((t) => t.kind !== "space");

// unquote is a quoted token's text as the server reads it: \" and \\ are
// escapes, any other backslash stays.
function unquote(text: string): string {
  const inner =
    text.endsWith('"') && text.length > 1 ? text.slice(1, -1) : text.slice(1);
  return inner.replace(/\\(["\\])/g, "$1");
}

// The parts of a query: its source (logs when it names none), the source's
// token, the braces' tokens when it has a filter, and the search words.
export type Shape = {
  source: string;
  named: Token | null;
  open: Token | null;
  close: Token | null;
  words: string[];
};

export function shape(src: string): Shape {
  const all = solid(tokens(src));
  const first = all[0];
  const second = all[1];
  const named =
    first?.kind === "word" &&
    (second?.kind === "lbrace" ||
      isSource(first.text) ||
      NOT_YET.includes(first.text))
      ? first
      : null;
  let i = named ? 1 : 0;
  let open: Token | null = null;
  let close: Token | null = null;
  if (all[i]?.kind === "lbrace") {
    open = all[i] ?? null;
    i++;
    while (i < all.length && all[i]?.kind !== "rbrace") i++;
    close = all[i] ?? null;
    i++;
  }
  const words: string[] = [];
  for (const t of all.slice(i)) {
    if (t.kind === "word") words.push(t.text);
    else if (t.kind === "string" && unquote(t.text))
      words.push(unquote(t.text));
  }
  return { source: named?.text ?? "logs", named, open, close, words };
}

// A query's piece and how to draw it: the source, a brace or bracket, an
// operator or keyword, a field name, a value, or plain text.
export type Paint = "source" | "punct" | "op" | "field" | "value" | "plain";
export type Piece = { text: string; paint: Paint; start: number; end: number };

const KEYWORDS = ["or", "and", "not"];

// paint is a query split for colouring, every character in one piece.
export function paint(src: string): Piece[] {
  const list = tokens(src);
  const meaningful = list
    .map((t, index) => ({ t, index }))
    .filter(({ t }) => t.kind !== "space");
  const order = new Map(meaningful.map(({ index }, n) => [index, n]));
  const firstSolid = meaningful[0]?.index;
  let depth = 0;
  return list.map((t, index) => {
    const n = order.get(index);
    const prev = n !== undefined && n > 0 ? meaningful[n - 1]?.t : undefined;
    const next = n !== undefined ? meaningful[n + 1]?.t : undefined;
    let kind: Paint = "plain";
    if (t.kind === "lbrace") {
      depth++;
      kind = "punct";
    } else if (t.kind === "rbrace") {
      depth = Math.max(depth - 1, 0);
      kind = "punct";
    } else if (t.kind === "lparen" || t.kind === "rparen" || t.kind === "comma")
      kind = "punct";
    else if (t.kind === "op") kind = "op";
    else if (depth > 0 && (t.kind === "word" || t.kind === "string")) {
      if (next?.kind === "op") kind = "field";
      else if (prev?.kind === "op") kind = "value";
      else if (KEYWORDS.includes(t.text)) kind = "op";
    } else if (
      index === firstSolid &&
      t.kind === "word" &&
      (isSource(t.text) || next?.kind === "lbrace")
    )
      kind = "source";
    return { text: t.text, paint: kind, start: t.start, end: t.end };
  });
}

// charIndex turns the server's byte offset into the query into an index in
// the string.
export function charIndex(src: string, bytes: number): number {
  const encoder = new TextEncoder();
  let used = 0;
  let i = 0;
  for (const ch of src) {
    if (used >= bytes) return i;
    used += encoder.encode(ch).length;
    i += ch.length;
  }
  return src.length;
}

// A value as a term writes it: bare when the lexer reads it as one word,
// quoted otherwise.
export function quote(value: string): string {
  const bare =
    value !== "" &&
    !KEYWORDS.includes(value) &&
    [...value].every((c) => !stops(c, true));
  return bare ? value : `"${value.replace(/[\\"]/g, (c) => `\\${c}`)}"`;
}

// A field name a term can carry: an @attribute's key must be one word.
export const nameable = (name: string) =>
  name !== "" && [...name].every((c) => !stops(c, true));

// A term at the top of a filter: name op value, with its offsets in the
// filter's text.
export type Term = {
  name: string;
  op: string;
  value: string;
  start: number;
  end: number;
};

// The terms at the top of a filter's text (not inside parentheses, not
// after not), and whether an or joins them.
function topOf(inner: string): { terms: Term[]; or: boolean } {
  const list = solid(tokens(`{${inner}`)).slice(1);
  let depth = 0;
  let or = false;
  const terms: Term[] = [];
  list.forEach((t, n) => {
    if (t.kind === "lparen") depth++;
    else if (t.kind === "rparen") depth = Math.max(depth - 1, 0);
    else if (depth === 0 && t.kind === "word" && t.text === "or")
      or ||= list[n + 1]?.kind !== "op";
    const opTok = list[n + 1];
    const valueTok = list[n + 2];
    const before = list[n - 1];
    if (
      depth === 0 &&
      t.kind === "word" &&
      opTok?.kind === "op" &&
      valueTok &&
      (valueTok.kind === "word" || valueTok.kind === "string") &&
      before?.kind !== "op" &&
      !(before?.kind === "word" && before.text === "not")
    )
      terms.push({
        name: t.text,
        op: opTok.text,
        value:
          valueTok.kind === "string" ? unquote(valueTok.text) : valueTok.text,
        start: t.start - 1,
        end: valueTok.end - 1
      });
  });
  return { terms, or };
}

// The terms at the top of a query's filter, and whether an or joins them.
export function filterOf(src: string): { terms: Term[]; or: boolean } {
  const s = shape(src);
  if (!s.open) return { terms: [], or: false };
  return topOf(src.slice(s.open.end, s.close ? s.close.start : src.length));
}

const OPPOSITE: Record<string, string> = { "=": "!=", "!=": "=" };

// withTerm is the query with name op value added to its filter, after the
// others, making the braces when there are none. Exclusions add up: a != is
// only ever added. An = takes the place of an = on the same name (a field
// can't equal two values), and a bound (>=, <) of the same bound. A term
// that turns over one already there (= for !=, on the same value) takes
// its place, and one already there leaves the query as it is. A filter with
// an or at its top is wrapped in parentheses first, so the new term narrows
// all of it. fallback is the source to name when the query names none.
export function withTerm(
  src: string,
  fallback: string,
  name: string,
  op: string,
  value: string
): string {
  const term = `${name}${op}${quote(value)}`;
  const s = shape(src);
  if (!s.open) {
    if (s.named)
      return `${src.slice(0, s.named.end)}{${term}}${src.slice(s.named.end)}`;
    const rest = src.trim();
    return `${fallback}{${term}}${rest ? ` ${rest}` : ""}`;
  }
  const innerStart = s.open.end;
  const innerEnd = s.close ? s.close.start : src.length;
  const inner = src.slice(innerStart, innerEnd);
  const after = s.close ? src.slice(s.close.start) : "}";
  const head = src.slice(0, innerStart);
  if (inner.trim() === "") return `${head}${term}${after}`;

  const { terms, or } = topOf(inner);
  if (or) return `${head}(${inner.trim()}) ${term}${after}`;
  const on = terms.filter((t) => t.name === name);
  if (on.some((t) => t.op === op && t.value === value)) return src;
  const target =
    on.find((t) => t.op === OPPOSITE[op] && t.value === value) ??
    (op === "!=" ? undefined : on.find((t) => t.op === op));
  if (target)
    return `${head}${inner.slice(0, target.start)}${term}${inner.slice(target.end)}${after}`;
  return `${head}${inner.trimEnd()} ${term}${after}`;
}
