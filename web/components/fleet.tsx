import { Badge } from "@/components/page"
import type { components } from "@/lib/api/schema"

type Labelled = { labels: Record<string, string> }

// Labels that say where a server is, shown in a column of their own.
export const PLACE_LABELS = ["city", "region", "lat", "lng"]

// Where a server is: its city, then its region.
export function Place({ server }: { server: Labelled }) {
  const city = server.labels.city
  const region = server.labels.region
  if (!city && !region) return <span className="text-ink-faint">–</span>
  return (
    <>
      {city}
      {city && region && " "}
      {region && (
        <span className="font-mono text-xs text-ink-muted">{region}</span>
      )}
    </>
  )
}

// A server's labels as badges, but for the ones that say where it is.
export function Labels({ labels }: { labels: Record<string, string> }) {
  const entries = Object.entries(labels)
    .filter(([key]) => !PLACE_LABELS.includes(key))
    .sort(([a], [b]) => (a < b ? -1 : a > b ? 1 : 0))
  return entries.flatMap(([key, value], i) => {
    const badge = (
      <Badge key={key} mono>
        {key}={value}
      </Badge>
    )
    return i === 0 ? [badge] : [" ", badge]
  })
}

export type ReleaseInfo = components["schemas"]["ReleaseInfo"]

// A release's version, as the pages show it: its first 12 characters.
export function shortVersion(version: string): string {
  return version.slice(0, 12)
}
