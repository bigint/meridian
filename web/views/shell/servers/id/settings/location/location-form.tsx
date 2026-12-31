import { useQuery } from "@tanstack/react-query";
import { CoordinateFields } from "@/components/map/coordinate-fields";
import { PendingPart } from "@/components/pending";
import { Alert } from "@/components/ui/alert";
import { Button } from "@/components/ui/button";
import { Card, CardBody, CardFooter, CardHeader } from "@/components/ui/card";
import { Field } from "@/components/ui/field";
import { onSubmit, problemsOf, useAction } from "@/lib/api/action";
import { queries } from "@/lib/api/queries";
import { useCan } from "@/lib/role";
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
  const writes = useCan("admin");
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
  return (
    <Card
      as="section"
      id="location"
      aria-labelledby="h-location"
      className="min-w-0"
    >
      <CardHeader id="h-location" title="Location" />
      <form onSubmit={onSubmit((fields) => save.mutate(fields))}>
        <fieldset disabled={!writes} className="contents">
          <CardBody>
            {error && (
              <Alert tone="bad">
                <p>{error}</p>
              </Alert>
            )}
            <CoordinateFields
              latitude={latitude}
              longitude={longitude}
              errors={errors}
              what="Server"
              after={
                <>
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
                          .filter(
                            (r) => r.live_servers > 0 || r.code === region
                          )
                          .map((r) => (
                            <option key={r.code} value={r.code}>
                              {r.code} · {r.city}
                            </option>
                          ))}
                      </select>
                    ) : (
                      <PendingPart queries={[regions]} what="the regions" />
                    )}
                  </Field>
                  <p className="text-xs text-ink-muted">
                    Leave both blank to take it off the map. An agent that
                    reports <code>lat</code> and <code>lng</code> labels
                    overrides this on its next snapshot.
                  </p>
                </>
              }
            />
          </CardBody>
          <CardFooter
            action={
              writes ? (
                <Button
                  type="submit"
                  variant="primary"
                  size="small"
                  disabled={save.isPending}
                >
                  Save
                </Button>
              ) : undefined
            }
          />
        </fieldset>
      </form>
    </Card>
  );
};
