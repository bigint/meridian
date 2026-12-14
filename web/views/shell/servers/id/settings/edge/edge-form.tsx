import { Alert } from "@/components/ui/alert";
import { Button } from "@/components/ui/button";
import { Card, CardBody, CardFooter, CardHeader } from "@/components/ui/card";
import { Check } from "@/components/ui/field";
import { onSubmit, problemsOf, useAction } from "@/lib/api/action";
import { useCan } from "@/lib/role";
import { setServerEdge } from "../../../changes";

export const EdgeCard = ({
  id,
  edge,
  region
}: {
  id: string;
  edge: boolean;
  region: string | null;
}) => {
  const writes = useCan("admin");
  const save = useAction({
    run: (form: FormData) => setServerEdge(id, form),
    done: () => ({ notice: "Edge saved." })
  });
  const { error } = problemsOf(save.error);
  return (
    <Card as="section" id="edge" aria-labelledby="h-edge" className="min-w-0">
      <CardHeader id="h-edge" title="Edge">
        <span className="text-xs font-normal text-ink-muted">
          region <span className="font-mono">{region ?? "none"}</span>
        </span>
      </CardHeader>
      <form onSubmit={onSubmit((fields) => save.mutate(fields))}>
        <fieldset disabled={!writes} className="contents">
          <CardBody>
            {error && (
              <Alert tone="bad">
                <p>{error}</p>
              </Alert>
            )}
            <Check>
              <input
                type="checkbox"
                name="edge"
                value="1"
                defaultChecked={edge}
              />
              <span className="flex flex-col gap-0.5">
                <span>Takes public traffic</span>
                <span className="text-xs text-ink-muted">
                  An edge serves the public routes; up to 25 edges, spread over
                  regions, run the tunnel&apos;s connector. Off, it still runs
                  services and serves them to the edges.
                </span>
              </span>
            </Check>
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
