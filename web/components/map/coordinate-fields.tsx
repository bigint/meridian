import { useState } from "react";
import { Field } from "@/components/ui/field";
import type { Problems } from "@/lib/api/action";
import { degrees, MiniMap } from "./world";

const text = (saved: number | null) => (saved === null ? "" : String(saved));

// Latitude and longitude, with a map of where they point as they are typed.
export const CoordinateFields = ({
  latitude,
  longitude,
  errors,
  what,
  before,
  after
}: {
  latitude: number | null;
  longitude: number | null;
  errors: Problems["errors"];
  what: string;
  before?: React.ReactNode;
  after?: React.ReactNode;
}) => {
  const [lat, setLat] = useState(text(latitude));
  const [lng, setLng] = useState(text(longitude));
  return (
    <div className="flex flex-wrap items-start gap-5">
      <div className="flex flex-[1_1_320px] flex-col gap-3">
        {before}
        <div className="grid max-w-112 grid-cols-2 gap-3">
          <Field label="Latitude" name="latitude" errors={errors}>
            <input
              type="number"
              name="latitude"
              id="latitude"
              className="font-mono"
              step="any"
              min={-90}
              max={90}
              inputMode="decimal"
              placeholder="50.11"
              defaultValue={text(latitude)}
              onChange={(e) => setLat(e.currentTarget.value)}
            />
          </Field>
          <Field label="Longitude" name="longitude" errors={errors}>
            <input
              type="number"
              name="longitude"
              id="longitude"
              className="font-mono"
              step="any"
              min={-180}
              max={180}
              inputMode="decimal"
              placeholder="8.68"
              defaultValue={text(longitude)}
              onChange={(e) => setLng(e.currentTarget.value)}
            />
          </Field>
        </div>
        {after}
      </div>
      <MiniMap latitude={degrees(lat)} longitude={degrees(lng)} what={what} />
    </div>
  );
};
