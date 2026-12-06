import { Flag } from "@/components/flag";
import { Badge } from "@/components/page";
import { NoValue } from "@/components/ui/text";
import {
  cloudflareLocation,
  nearestCloudflareLocation
} from "@/lib/cloudflare-locations";

type Labelled = {
  labels: Record<string, string>;
  latitude?: number | null;
  longitude?: number | null;
};

// Labels that say where a server is, shown in a column of their own.
const PLACE_LABELS = ["city", "region", "country", "lat", "lng"];

// How far from a Cloudflare location a server's coordinates may be and still
// take its country.
const NEAR_KM = 150;

// The country a server is in, as an ISO alpha-2 code: its country label,
// else its region label when that is an airport code Cloudflare has a
// location at (blr, lhr), else the Cloudflare location near its coordinates.
// "" when none says.
export const countryOf = (server: Labelled): string => {
  const label = server.labels.country?.trim();
  if (label) return label.toUpperCase();
  const region = server.labels.region?.trim() ?? "";
  const byCode = /^[a-z]{3}$/i.test(region) ? cloudflareLocation(region) : null;
  if (byCode) return byCode.country;
  if (server.latitude != null && server.longitude != null)
    return (
      nearestCloudflareLocation(server.latitude, server.longitude, NEAR_KM)
        ?.country ?? ""
    );
  return "";
};

// Where a server is: its flag, its city, then its region.
export const Place = ({ server }: { server: Labelled }) => {
  const city = server.labels.city;
  const region = server.labels.region;
  const country = countryOf(server);
  if (!city && !region && !country) return <NoValue />;
  return (
    <span className="inline-flex items-center gap-1.5">
      {country && <Flag code={country} label={!city && !region} />}
      {city}
      {region && (
        <span className="font-mono text-xs text-ink-muted">{region}</span>
      )}
    </span>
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
