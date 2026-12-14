// Does not merge conflicting utilities: give each property one source.
export const cx = (...parts: (string | false | null | undefined)[]): string => {
  return parts.filter(Boolean).join(" ");
};
