import { useQuery } from "@tanstack/react-query";
import { Flag } from "@/components/flag";
import { countryOf } from "@/components/fleet";
import { FieldErrors } from "@/components/form-errors";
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
// instead. Saving applies at once, not on deploy.
export const NodesCard = ({
  id,
  nodeIds,
  hasVolume
}: {
  id: string;
  nodeIds: string[];
  hasVolume: boolean;
}) => {
  const servers = useQuery(queries.servers());
  const save = useAction({
    run: (form: FormData) => setServiceNodes(id, form),
    done: () => ({ notice: "Nodes saved." })
  });
  const { error, errors } = problemsOf(save.error);
  const nodes = (servers.data?.servers ?? []).filter((s) => s.live_node);
  return (
    <Card as="section" id="nodes" aria-labelledby="h-nodes" className="min-w-0">
      <CardHeader id="h-nodes" title="Nodes" />
      <form onSubmit={onSubmit((fields) => save.mutate(fields))}>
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
                        defaultChecked={nodeIds.includes(n.id)}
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
            {nodeIds.length === 0
              ? "Meridian picks one on its first deploy. "
              : "Applies at once. "}
            {hasVolume
              ? "With a volume it runs on one node: moving it starts its data empty on the new one."
              : "It runs a copy on each node ticked."}
          </span>
        </CardFooter>
      </form>
    </Card>
  );
};
