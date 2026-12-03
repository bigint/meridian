// cx joins class names and drops the falsy parts, so a condition reads
// cx("a", open && "b"). It does not merge conflicting utilities: give each
// property one source.
export function cx(...parts: (string | false | null | undefined)[]): string {
  return parts.filter(Boolean).join(" ");
}
