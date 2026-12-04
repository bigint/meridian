"use client";

import { useQuery } from "@tanstack/react-query";
import { useState } from "react";
import { FieldErrors } from "@/components/form-errors";
import { Spinner } from "@/components/pending";
import { CardBody, CardFoot, SettingsCard } from "@/components/settings/layout";
import { Alert } from "@/components/ui/alert";
import { Button } from "@/components/ui/button";
import { Check } from "@/components/ui/field";
import { onSubmit, problemsOf, useAction } from "@/lib/api/action";
import { queries } from "@/lib/api/queries";
import { setProjectNodes } from "../../../../changes";

// NodesCard picks the nodes a project runs on: every node, or only the
// ticked ones. A service without a volume runs on each of them; one with a
// volume runs on one.
export const NodesCard = ({
  id,
  nodeIds
}: {
  id: number;
  nodeIds: number[];
}) => {
  const servers = useQuery(queries.servers({}));
  const [some, setSome] = useState(nodeIds.length > 0);
  const save = useAction({
    run: (form: FormData) => setProjectNodes(id, form),
    done: () => ({ notice: "Nodes saved." })
  });
  const { error, errors } = problemsOf(save.error);
  const nodes = (servers.data?.servers ?? []).filter((s) => s.live_node);
  return (
    <SettingsCard id="nodes" title="Nodes">
      <form onSubmit={onSubmit((fields) => save.mutate(fields))}>
        <CardBody>
          {error && (
            <Alert tone="bad">
              <p>{error}</p>
            </Alert>
          )}
          <fieldset className="flex flex-col gap-2">
            <legend className="text-xs font-medium text-ink-muted">
              Runs on
            </legend>
            <Check align="center">
              <input
                type="radio"
                name="runs_on"
                value="all"
                checked={!some}
                onChange={() => setSome(false)}
              />
              All nodes
            </Check>
            <Check align="center">
              <input
                type="radio"
                name="runs_on"
                value="some"
                checked={some}
                onChange={() => setSome(true)}
              />
              These nodes
            </Check>
            {some &&
              (servers.data ? (
                <div className="flex flex-col gap-2 pl-6">
                  {nodes.length === 0 && (
                    <p className="text-sm text-ink-muted">No nodes yet.</p>
                  )}
                  {nodes.map((n) => (
                    <Check key={n.id} align="center">
                      <input
                        type="checkbox"
                        name="node"
                        value={n.id}
                        defaultChecked={nodeIds.includes(n.id)}
                      />
                      <span className="font-mono">{n.name}</span>
                    </Check>
                  ))}
                </div>
              ) : (
                <Spinner />
              ))}
            <FieldErrors errors={errors} name="node_ids" />
          </fieldset>
        </CardBody>
        <CardFoot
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
            A service without a volume runs on every one of them; one with a
            volume runs on one.
          </span>
        </CardFoot>
      </form>
    </SettingsCard>
  );
};
