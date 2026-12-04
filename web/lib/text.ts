// formatNumber is a whole count with thousands separators: "12,480".
export const formatNumber = (n: number): string => {
  return n.toLocaleString("en-US");
};

// pluralize is a count and its noun: "1 parse error", "2 parse errors",
// "12,480 lines". plural is the noun's plural when it isn't singular + s.
export const pluralize = (
  count: number,
  singular: string,
  plural = `${singular}s`
): string => {
  return `${formatNumber(count)} ${count === 1 ? singular : plural}`;
};

// toSentence joins items: "a", "a and b",
// "a, b, and c".
export const toSentence = (items: string[]): string => {
  if (items.length <= 1) return items.join("");
  if (items.length === 2) return `${items[0]} and ${items[1]}`;
  return `${items.slice(0, -1).join(", ")}, and ${items[items.length - 1]}`;
};

// truncate returns text of at most length characters; a longer text ends in
// "..." within that length.
export const truncate = (text: string, length: number): string => {
  const characters = Array.from(text);
  if (characters.length <= length) return text;
  return `${characters.slice(0, Math.max(length - 3, 0)).join("")}...`;
};

// sentenceCase is an identifier as words: "in_sync" is "In sync".
export const sentenceCase = (text: string): string => {
  const words = text.replace(/[_-]+/g, " ").trim();
  return words.charAt(0).toUpperCase() + words.slice(1);
};

// parameterize turns text into a lowercase, dash-separated id: "Parse errors"
// is "parse-errors".
export const parameterize = (text: string): string => {
  return text
    .normalize("NFKD")
    .replace(/[̀-ͯ]/g, "")
    .toLowerCase()
    .replace(/[^a-z0-9_-]+/g, "-")
    .replace(/-{2,}/g, "-")
    .replace(/^-|-$/g, "");
};

// fnv1a is a short, fast hash of text (32-bit FNV-1a, base 36): what a
// repeat check keeps instead of the text. Not for anything secret.
export const fnv1a = (text: string): string => {
  let h = 0x811c9dc5;
  for (let i = 0; i < text.length; i++) {
    h ^= text.charCodeAt(i);
    h = Math.imul(h, 0x01000193);
  }
  return (h >>> 0).toString(36);
};
