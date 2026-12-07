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

const PLACE_LABELS = ["city", "region", "country", "lat", "lng"];

const NEAR_KM = 150;

// Country label, else a region that is a Cloudflare airport code, else the nearest Cloudflare location.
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
