// pluralize is "1 parse error" or "2 parse errors": Rails' pluralize for the
// regular plurals the pages use.
export function pluralize(count: number, singular: string): string {
  return `${count} ${count === 1 ? singular : `${singular}s`}`
}

// toSentence joins items as Rails' to_sentence does: "a", "a and b",
// "a, b, and c".
export function toSentence(items: string[]): string {
  if (items.length <= 1) return items.join("")
  if (items.length === 2) return `${items[0]} and ${items[1]}`
  return `${items.slice(0, -1).join(", ")}, and ${items[items.length - 1]}`
}

// truncate returns text of at most length characters; a longer text ends in
// "..." within that length.
export function truncate(text: string, length: number): string {
  const characters = Array.from(text)
  if (characters.length <= length) return text
  return characters.slice(0, Math.max(length - 3, 0)).join("") + "..."
}

// parameterize turns text into a lowercase, dash-separated id: "Parse errors"
// is "parse-errors".
export function parameterize(text: string): string {
  return text
    .normalize("NFKD")
    .replace(/[̀-ͯ]/g, "")
    .toLowerCase()
    .replace(/[^a-z0-9_-]+/g, "-")
    .replace(/-{2,}/g, "-")
    .replace(/^-|-$/g, "")
}
