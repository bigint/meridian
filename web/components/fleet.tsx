import { Badge } from "@/components/page";
import { NoValue } from "@/components/ui/text";

type Labelled = { labels: Record<string, string> };

// Labels that say where a server is, shown in a column of their own.
const PLACE_LABELS = ["city", "region", "lat", "lng"];

// Where a server is: its city, then its region.
export const Place = ({ server }: { server: Labelled }) => {
  const city = server.labels.city;
  const region = server.labels.region;
  if (!city && !region) return <NoValue />;
  return (
    <>
      {city}
      {city && region && " "}
      {region && (
        <span className="font-mono text-xs text-ink-muted">{region}</span>
      )}
    </>
  );
};

// A server's labels as badges, but for the ones that say where it is.
export const Labels = ({ labels }: { labels: Record<string, string> }) => {
  const entries = Object.entries(labels)
    .filter(([key]) => !PLACE_LABELS.includes(key))
    .sort(([a], [b]) => (a < b ? -1 : a > b ? 1 : 0));
  return entries.flatMap(([key, value], i) => {
    const badge = (
      <Badge key={key} mono>
        {key}={value}
      </Badge>
    );
    return i === 0 ? [badge] : [" ", badge];
  });
};
