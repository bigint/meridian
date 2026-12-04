"use client";

import { useState } from "react";
import { degrees, MiniGlobe } from "@/components/map/mini-globe";
import { AlertBox } from "@/components/page";
import { CardBody, CardFoot, SettingsCard } from "@/components/settings/layout";
import { Button } from "@/components/ui/button";
import { Field } from "@/components/ui/field";
import { onSubmit, problemsOf, useAction } from "@/lib/api/action";
import { locateServer } from "../../../changes";

// LocationCard places a server on the map; blank fields take it off.
export const LocationCard = ({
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
    <SettingsCard id="location" title="Location" end="shown on the map">
      <form onSubmit={onSubmit((fields) => save.mutate(fields))}>
        <CardBody>
          {error && (
            <AlertBox tone="bad">
              <p>{error}</p>
            </AlertBox>
          )}
          <div className="flex flex-wrap items-start gap-5">
            <div className="flex flex-[1_1_320px] flex-col gap-3">
              <div className="grid max-w-112 grid-cols-[repeat(auto-fit,minmax(140px,1fr))] gap-3">
                <Field label="Latitude" name="latitude" errors={errors}>
                  <input
                    type="number"
                    id="latitude"
                    name="latitude"
                    className="font-mono"
                    step="any"
                    min={-90}
                    max={90}
                    inputMode="decimal"
                    placeholder="50.11"
                    defaultValue={value(latitude)}
                    onChange={(e) => setLat(e.currentTarget.value)}
                  />
                </Field>
                <Field label="Longitude" name="longitude" errors={errors}>
                  <input
                    type="number"
                    id="longitude"
                    name="longitude"
                    className="font-mono"
                    step="any"
                    min={-180}
                    max={180}
                    inputMode="decimal"
                    placeholder="8.68"
                    defaultValue={value(longitude)}
                    onChange={(e) => setLng(e.currentTarget.value)}
                  />
                </Field>
              </div>
              <p className="text-xs text-ink-muted">
                Leave both blank to take it off the map. An agent that reports{" "}
                <code>lat</code> and <code>lng</code> labels overrides this on
                its next snapshot.
              </p>
            </div>
            <MiniGlobe
              latitude={degrees(lat)}
              longitude={degrees(lng)}
              what="Server"
            />
          </div>
        </CardBody>
        <CardFoot>
          <Button
            type="submit"
            variant="primary"
            size="small"
            disabled={save.isPending}
          >
            Save
          </Button>
        </CardFoot>
      </form>
    </SettingsCard>
  );
};
