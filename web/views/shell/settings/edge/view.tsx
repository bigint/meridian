import { useQuery } from "@tanstack/react-query";
import { AutoRefresh } from "@/components/auto-refresh";
import { DnsRecords } from "@/components/dns-records";
import { FormProblems } from "@/components/form-errors";
import { Link } from "@/components/link";
import { Pending } from "@/components/pending";
import { SettingsTab } from "@/components/settings/layout";
import { Alert } from "@/components/ui/alert";
import { Button } from "@/components/ui/button";
import { Card, CardBody, CardFooter, CardHeader } from "@/components/ui/card";
import { Field } from "@/components/ui/field";
import { onSubmit, problemsOf, useAction } from "@/lib/api/action";
import { queries } from "@/lib/api/queries";
import type { Edge } from "@/lib/api/types";
import { saveEdgeAddress } from "../changes";

const AddressCard = ({ edge }: { edge: Edge }) => {
  const save = useAction({
    run: saveEdgeAddress,
    done: () => ({ notice: "Edge address saved." })
  });
  const state = problemsOf(save.error);
  return (
    <Card as="section" aria-labelledby="h-edge-address" className="min-w-0">
      <CardHeader id="h-edge-address" title="Edge address" />
      <form onSubmit={onSubmit((fields) => save.mutate(fields))}>
        <CardBody>
          <FormProblems error={save.error} fields={["address"]} />
          <Field
            label="Address"
            hint="Every domain points here with one CNAME record. Meridian's edges answer DNS for it, each visitor sent to the nearest."
            name="address"
            errors={state.errors}
          >
            <input
              type="text"
              name="address"
              id="address"
              placeholder="edge.example.com"
              defaultValue={edge.address ?? ""}
              autoComplete="off"
              spellCheck={false}
            />
          </Field>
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
          Changing it means changing every domain&apos;s record.
        </CardFooter>
      </form>
    </Card>
  );
};

const NameserversCard = ({ edge }: { edge: Edge }) => {
  const address = edge.address;
  return (
    <Card as="section" aria-labelledby="h-edge-ns" className="min-w-0">
      <CardHeader id="h-edge-ns" title="Nameservers" />
      <CardBody>
        {edge.nameservers.length === 0 ? (
          <Alert tone="warn">
            <p>
              No server answers DNS for the edge address yet. On a server with a
              public IPv4 address, turn on{" "}
              <span className="font-medium">Answers DNS</span> in its{" "}
              <Link
                className="text-accent underline decoration-ink-subtle underline-offset-2 hover:decoration-current"
                href="/servers"
              >
                Edge settings
              </Link>
              . Two or more, in different places, keep it answering when one is
              down.
            </p>
          </Alert>
        ) : (
          <div className="flex flex-col gap-3">
            <p className="text-sm text-ink-muted">
              Add these at the DNS host of the zone that holds {address}. The A
              records are its glue: they say where the nameservers are.
            </p>
            <DnsRecords
              records={edge.records}
              label="Records that hand the edge address to its nameservers"
            />
            {edge.nameservers.length === 1 && (
              <Alert tone="warn">
                <p>
                  One nameserver: while it is down, no domain resolves. Add a
                  second on another server.
                </p>
              </Alert>
            )}
          </div>
        )}
      </CardBody>
    </Card>
  );
};

export const EdgeView = () => {
  const edge = useQuery(queries.edge());
  const it = edge.data;
  return (
    <SettingsTab title="Edge">
      <AutoRefresh topics={["settings", "fleet"]} />
      {!it ? (
        <Pending queries={[edge]} />
      ) : (
        <>
          <AddressCard edge={it} />
          {it.address && <NameserversCard edge={it} />}
        </>
      )}
    </SettingsTab>
  );
};
