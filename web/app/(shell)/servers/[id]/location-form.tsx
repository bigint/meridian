"use client";

import { useState } from "react";
import { degrees, MiniGlobe } from "@/components/map/mini-globe";
import { Button } from "@/components/ui/button";
import { Field, Filters } from "@/components/ui/field";
import { onSubmit, problemsOf, useAction } from "@/lib/api/action";
import { locateServer } from "../changes";

export const LocationForm = ({
  id,
  latitude,
  longitude
}: {
  id: number;
  latitude: number | null;
  longitude: number | null;
}) => {
  const save = useAction({
    run: (form: FormData) => locateServer(id, form),
    done: () => ({ notice: "Location saved." })
  });
  const { error, errors } = problemsOf(save.error);
  const value = (saved: number | null) => (saved === null ? "" : String(saved));
  // What is typed, for the globe to follow before it is saved.
  const [lat, setLat] = useState(value(latitude));
  const [lng, setLng] = useState(value(longitude));
  return (
    <div className="flex flex-col gap-4">
      <MiniGlobe
        latitude={degrees(lat)}
        longitude={degrees(lng)}
        what="Server"
        className="mx-auto max-w-48"
      />
      <Filters onSubmit={onSubmit((fields) => save.mutate(fields))}>
        <Field label="Latitude" name="latitude" errors={errors}>
          <input
            type="number"
            id="latitude"
            name="latitude"
            step="any"
            min={-90}
            max={90}
            defaultValue={value(latitude)}
            onChange={(e) => setLat(e.currentTarget.value)}
          />
        </Field>
        <Field label="Longitude" name="longitude" errors={errors}>
          <input
            type="number"
            id="longitude"
            name="longitude"
            step="any"
            min={-180}
            max={180}
            defaultValue={value(longitude)}
            onChange={(e) => setLng(e.currentTarget.value)}
          />
        </Field>
        <Button type="submit" disabled={save.isPending}>
          Save location
        </Button>
        {error && <p className="text-xs text-bad">{error}</p>}
      </Filters>
    </div>
  );
};
