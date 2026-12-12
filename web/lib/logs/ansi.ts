// Container text only ever reaches the page as text, never as markup.

export interface Segment {
  text: string;
  classes: readonly string[];
}

// Control characters, other than tab and newline, are cut from whatever is drawn.
// biome-ignore lint/suspicious/noControlCharactersInRegex: matching control characters is the point
export const CONTROLS = /[\x00-\x08\x0b-\x1f\x7f]/g;

// Shared so plain lines allocate nothing.
export const PLAIN: readonly string[] = Object.freeze([]);

// SGR becomes classes; every other escape (cursor moves, OSC titles) is cut.
const ESCAPE =
  // biome-ignore lint/suspicious/noControlCharactersInRegex: matching escape sequences is the point
  /\x1b(?:\[([0-?]*)[ -/]*([@-~])|\][^\x07\x1b]*(?:\x07|\x1b\\)?|[@-Z\\-_]|[\s\S]?)/g;
interface Style {
  color: number | null;
  bold: boolean;
  dim: boolean;
  italic: boolean;
  underline: boolean;
}

const RESET: Readonly<Style> = Object.freeze({
  color: null,
  bold: false,
  dim: false,
  italic: false,
  underline: false
});

const isColor = (code: number) =>
  (code >= 30 && code <= 37) || (code >= 90 && code <= 97);

const applySgr = (style: Style, params: string): Style => {
  const codes =
    params === ""
      ? [0]
      : params.split(";").map((code) => (code === "" ? 0 : Number(code)));
  const next = { ...style };

  for (let index = 0; index < codes.length; index++) {
    const code = codes[index] ?? 0;
    if (code === 0) Object.assign(next, RESET);
    else if (code === 1) next.bold = true;
    else if (code === 2) next.dim = true;
    else if (code === 3) next.italic = true;
    else if (code === 4) next.underline = true;
    else if (code === 22) Object.assign(next, { bold: false, dim: false });
    else if (code === 23) next.italic = false;
    else if (code === 24) next.underline = false;
    else if (code === 39) next.color = null;
    else if (isColor(code)) next.color = code;
    else if (code === 38 || code === 48)
      index += codes[index + 1] === 5 ? 2 : codes[index + 1] === 2 ? 4 : 0; // 256 and truecolour: skip their arguments
  }
  return next;
};

const classesFor = (style: Style): readonly string[] => {
  const classes: string[] = [];
  if (style.color) classes.push(`ansi-${style.color}`);
  if (style.bold) classes.push("ansi-bold");
  if (style.dim) classes.push("ansi-dim");
  if (style.italic) classes.push("ansi-italic");
  if (style.underline) classes.push("ansi-underline");
  return classes.length ? classes : PLAIN;
};

export const parseAnsi = (message: string): Segment[] => {
  if (!message.includes("\x1b"))
    return [{ text: message.replace(CONTROLS, ""), classes: PLAIN }];

  const segments: Segment[] = [];
  let style: Style = RESET;
  let last = 0;
  const push = (text: string) => {
    text = text.replace(CONTROLS, "");
    if (text) segments.push({ text, classes: classesFor(style) });
  };

  for (const match of message.matchAll(ESCAPE)) {
    push(message.slice(last, match.index));
    last = match.index + match[0].length;
    const [, params = "", final] = match;
    if (final === "m" && /^[0-9;]*$/.test(params))
      style = applySgr(style, params);
  }
  push(message.slice(last));
  return segments;
};
