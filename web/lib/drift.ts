// The drift states, in the order the board shows them, with their words.
export const STATES = [
  "in_sync",
  "drifted",
  "missing",
  "stray",
  "stale",
  "unknown",
] as const

export type DriftState = (typeof STATES)[number]

export const LABELS: Record<string, string> = {
  in_sync: "In sync",
  drifted: "Drifted",
  missing: "Missing",
  stray: "Stray",
  stale: "Stale",
  unknown: "Unknown",
}

export const MEANINGS: Record<string, string> = {
  in_sync: "Running exactly the version Git says.",
  drifted:
    "Running, but not the version Git says. A deploy may be rolling out, or stopped part-way.",
  missing: "Git says it should run here, but nothing is running.",
  stray: "Running here, but Git doesn't put it here.",
  stale:
    "The server's agent stopped reporting, so its last report may be out of date.",
  unknown:
    "Nothing to compare yet: no agent on the server, or no version file for the app.",
}

export const CHIP_TONES: Record<string, string> = {
  in_sync: "txt-ok",
  drifted: "txt-warn",
  missing: "txt-bad",
  stray: "txt-info",
  stale: "txt-muted",
  unknown: "txt-muted",
  deploying: "txt-info",
}

// pathWith is a path with its query changed: undefined or "" drops a key.
// Built as a string, so a query can never pick the link's host.
export function pathWith(
  path: string,
  query: Record<string, string | undefined>,
  changes: Record<string, string | number | undefined>,
  anchor?: string,
): string {
  const params = new URLSearchParams()
  const merged: Record<string, string | number | undefined> = {
    ...query,
    ...changes,
  }
  for (const [key, value] of Object.entries(merged)) {
    if (value !== undefined && value !== "") params.set(key, String(value))
  }
  const search = params.toString()
  return `${path}${search ? `?${search}` : ""}${anchor ? `#${anchor}` : ""}`
}

// One query value from Next's searchParams: the first when repeated.
export function param(
  value: string | string[] | undefined,
): string | undefined {
  return Array.isArray(value) ? value[0] : value
}
