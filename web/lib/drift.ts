// The drift states' words.
export const LABELS: Record<string, string> = {
  in_sync: "In sync",
  missing: "Missing",
  stray: "Stray",
  stale: "Stale",
  unknown: "Unknown"
};

// pathWith is a path with its query changed: undefined or "" drops a key.
// Built as a string, so a query can never pick the link's host.
export const pathWith = (
  path: string,
  query: Record<string, string | undefined>,
  changes: Record<string, string | number | undefined>,
  anchor?: string
): string => {
  const params = new URLSearchParams();
  const merged: Record<string, string | number | undefined> = {
    ...query,
    ...changes
  };
  for (const [key, value] of Object.entries(merged)) {
    if (value !== undefined && value !== "") params.set(key, String(value));
  }
  const search = params.toString();
  return `${path}${search ? `?${search}` : ""}${anchor ? `#${anchor}` : ""}`;
};
