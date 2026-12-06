import { useQuery } from "@tanstack/react-query";
import { Flag } from "@/components/flag";
import { countryOf } from "@/components/fleet";
import { FieldErrors } from "@/components/form-errors";
import { Badge } from "@/components/page";
import { Spinner } from "@/components/pending";
import { Alert } from "@/components/ui/alert";
import { Button } from "@/components/ui/button";
import { Card, CardBody, CardFooter, CardHeader } from "@/components/ui/card";
import { Check } from "@/components/ui/field";
import { onSubmit, problemsOf, useAction } from "@/lib/api/action";
import { queries } from "@/lib/api/queries";
import { setServiceNodes } from "../../../changes";

// NodesCard picks the nodes a service runs on, a copy on each: one by
// default, which Meridian picks on its first deploy, or more to run it in
// several places. A service with a volume runs on one, so it gets a radio
// instead. Saving stages them, as the other settings do: they move it when
// the changes deploy.
export const NodesCard = ({
  id,
  nodeIds,
  draftNodeIds,
  hasVolume
}: {
  id: string;
  nodeIds: string[];
  draftNodeIds: string[] | null;
  hasVolume: boolean;
}) => {
  const servers = useQuery(queries.servers());
  const save = useAction({
    run: (form: FormData) => setServiceNodes(id, form),
    done: () => ({ notice: "Staged. Deploy the changes to apply them." })
  });
  const { error, errors } = problemsOf(save.error);
  const nodes = (servers.data?.servers ?? []).filter((s) => s.live_node);
  const shown = draftNodeIds ?? nodeIds;
  return (
    <Card as="section" id="nodes" aria-labelledby="h-nodes" className="min-w-0">
      <CardHeader id="h-nodes" title="Nodes">
        {draftNodeIds && <Badge tone="info">Nodes staged</Badge>}
      </CardHeader>
      {/* The ticks start over from what is stored when it changes: a save,
          a Discard or a deploy. */}
      <form
        key={shown.join()}
        onSubmit={onSubmit((fields) => save.mutate(fields))}
      >
        <CardBody>
          {error && (
            <Alert tone="bad">
              <p>{error}</p>
            </Alert>
          )}
          <fieldset className="flex flex-col gap-2">
            <legend className="sr-only">Runs on</legend>
            {servers.data ? (
              <>
                {nodes.length === 0 && (
                  <p className="text-sm text-ink-muted">No nodes yet.</p>
                )}
                {nodes.map((n) => {
                  const country = countryOf(n);
                  const place = [n.labels.city, n.labels.region]
                    .filter(Boolean)
                    .join(" · ");
                  return (
                    <Check key={n.id} align="center">
                      <input
                        type={hasVolume ? "radio" : "checkbox"}
                        name="node"
                        value={n.id}
                        defaultChecked={shown.includes(n.id)}
                      />
                      <span className="inline-flex min-w-0 items-center gap-2">
                        {country && <Flag code={country} />}
                        <span className="font-mono">{n.name}</span>
                        {place && (
                          <span className="truncate text-ink-muted">
                            {place}
                          </span>
                        )}
                      </span>
                    </Check>
                  );
                })}
              </>
            ) : (
              <Spinner />
            )}
            <FieldErrors errors={errors} name="node_ids" />
          </fieldset>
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
        >
          <span>
            {shown.length === 0
              ? "Meridian picks one on its first deploy. "
              : "Deploys with the other staged changes. "}
            {hasVolume
              ? "With a volume it runs on one node: moving it starts its data empty on the new one."
              : "It runs a copy on each node ticked; the old ones serve until the new ones are healthy."}
          </span>
        </CardFooter>
      </form>
    </Card>
  );
};
