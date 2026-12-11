import { useQuery } from "@tanstack/react-query";
import { useState } from "react";
import { degrees, MiniMap } from "@/components/map/world";
import { Spinner } from "@/components/pending";
import { Alert } from "@/components/ui/alert";
import { Button } from "@/components/ui/button";
import { Card, CardBody, CardFooter, CardHeader } from "@/components/ui/card";
import { Field } from "@/components/ui/field";
import { onSubmit, problemsOf, useAction } from "@/lib/api/action";
import { queries } from "@/lib/api/queries";
import { locateServer, setServerRegion } from "../../../changes";

export const LocationCard = ({
  id,
  latitude,
  longitude,
  region
}: {
  id: string;
  latitude: number | null;
  longitude: number | null;
  region: string | null;
}) => {
  const save = useAction({
    run: async (form: FormData) => {
      await locateServer(id, form);
      const picked = String(form.get("region") ?? "");
      if (picked !== "" && picked !== (region ?? "")) {
        await setServerRegion(id, picked);
      }
    },
    done: () => ({ notice: "Location saved." })
  });
  const { error, errors } = problemsOf(save.error);
  const regions = useQuery(queries.regions());
  const value = (saved: number | null) => (saved === null ? "" : String(saved));
  const [lat, setLat] = useState(value(latitude));
  const [lng, setLng] = useState(value(longitude));
  return (
    <Card
      as="section"
      id="location"
      aria-labelledby="h-location"
      className="min-w-0"
    >
      <CardHeader id="h-location" title="Location">
        <span className="text-xs font-normal text-ink-muted">
          shown on the map
        </span>
      </CardHeader>
      <form onSubmit={onSubmit((fields) => save.mutate(fields))}>
        <CardBody>
          {error && (
            <Alert tone="bad">
              <p>{error}</p>
            </Alert>
          )}
          <div className="flex flex-wrap items-start gap-5">
            <div className="flex flex-[1_1_320px] flex-col gap-3">
              <div className="grid max-w-112 grid-cols-2 gap-3">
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
              <Field label="Region" name="region" errors={errors}>
                {regions.data ? (
                  <select
                    id="region"
                    name="region"
                    className="max-w-112"
                    defaultValue={region ?? ""}
                  >
                    {region === null && (
                      <option value="">Choose a region</option>
                    )}
                    {/* Only regions the fleet has a live server in, and this server's own. */}
                    {regions.data
                      .filter((r) => r.live_servers > 0 || r.code === region)
                      .map((r) => (
                        <option key={r.code} value={r.code}>
                          {r.code} · {r.city}
                        </option>
                      ))}
                  </select>
                ) : (
                  <Spinner />
                )}
              </Field>
              <p className="text-xs text-ink-muted">
                Leave both blank to take it off the map. An agent that reports{" "}
                <code>lat</code> and <code>lng</code> labels overrides this on
                its next snapshot.
              </p>
            </div>
            <MiniMap
              latitude={degrees(lat)}
              longitude={degrees(lng)}
              what="Server"
            />
          </div>
        </CardBody>
        <CardFooter
          action={
            <Button
              type="submit"
              variant="primary"
              size="small"
              disabled={save.isPending}
            >
              Save
            </Button>
          }
        />
      </form>
    </Card>
  );
};
