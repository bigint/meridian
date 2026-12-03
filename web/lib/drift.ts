// The drift states, in the order the board shows them, with their words.
export const STATES = [
  "in_sync",
  "drifted",
  "missing",
  "stray",
  "stale",
  "unknown"
] as const;

export const LABELS: Record<string, string> = {
  in_sync: "In sync",
  drifted: "Drifted",
  missing: "Missing",
  stray: "Stray",
  stale: "Stale",
  unknown: "Unknown"
};

export const MEANINGS: Record<string, string> = {
  in_sync: "Running exactly the version of its active deployment.",
  drifted:
    "Running, but not the version of its active deployment. A deploy may be rolling out, or stopped part-way.",
  missing: "Meridian places it here, but nothing is running.",
  stray: "Running here, but Meridian doesn't place it here.",
  stale:
    "The server's agent stopped reporting, so its last report may be out of date.",
  unknown:
    "Nothing to compare yet: no agent on the server, or no active deployment."
};

// pathWith is a path with its query changed: undefined or "" drops a key.
// Built as a string, so a query can never pick the link's host.
export function pathWith(
  path: string,
  query: Record<string, string | undefined>,
  changes: Record<string, string | number | undefined>,
  anchor?: string
): string {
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
}

// One query value from Next's searchParams: the first when repeated.
export function param(
  value: string | string[] | undefined
): string | undefined {
  return Array.isArray(value) ? value[0] : value;
}
