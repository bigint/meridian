import { Alert } from "@/components/ui/alert";
import { Button } from "@/components/ui/button";
import { Card, CardBody, CardFooter, CardHeader } from "@/components/ui/card";
import { Check, Field } from "@/components/ui/field";
import { onSubmit, problemsOf, useAction } from "@/lib/api/action";
import { useCan } from "@/lib/role";
import { setServerEdge } from "../../../changes";

export const EdgeCard = ({
  id,
  edge,
  region,
  publicIPv4,
  publicIPv6,
  nameserver
}: {
  id: string;
  edge: boolean;
  region: string | null;
  publicIPv4: string | null;
  publicIPv6: string | null;
  nameserver: boolean;
}) => {
  const writes = useCan("admin");
  const save = useAction({
    run: (form: FormData) => setServerEdge(id, form),
    done: () => ({ notice: "Edge saved." })
  });
  const { error, errors } = problemsOf(save.error);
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
                  An edge takes visitors on ports 80 and 443 and is in the edge
                  address&apos;s DNS answers while it is reachable. Off, it
                  still runs services and serves them to the edges.
                </span>
              </span>
            </Check>
            <Field
              label="Public IPv4"
              name="public_ipv4"
              errors={errors}
              hint="The address visitors reach this server at. Behind 1:1 NAT, the outside address, not the host's own. An edge without one takes no public traffic."
              className="max-w-80"
            >
              <input
                type="text"
                id="public_ipv4"
                name="public_ipv4"
                className="font-mono"
                inputMode="decimal"
                placeholder="203.0.113.7"
                defaultValue={publicIPv4 ?? ""}
              />
            </Field>
            <Field
              label="Public IPv6"
              name="public_ipv6"
              errors={errors}
              hint="Optional, and not used yet: edges take visitors and answer DNS on IPv4 only."
              className="max-w-80"
            >
              <input
                type="text"
                id="public_ipv6"
                name="public_ipv6"
                className="font-mono"
                placeholder="2001:db8::7"
                defaultValue={publicIPv6 ?? ""}
              />
            </Field>
            <Check>
              <input
                type="checkbox"
                name="nameserver"
                value="1"
                defaultChecked={nameserver}
              />
              <span className="flex flex-col gap-0.5">
                <span>Answers DNS</span>
                <span className="text-xs text-ink-muted">
                  Answers DNS for the edge address on port 53. Pick two or more
                  edges in different regions, on hosting that filters attacks.
                </span>
              </span>
            </Check>
            {errors?.nameserver?.map((message) => (
              <Alert key={message} tone="bad">
                <p>{message}</p>
              </Alert>
            ))}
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
