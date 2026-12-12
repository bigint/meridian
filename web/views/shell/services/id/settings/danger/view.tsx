import { useQuery } from "@tanstack/react-query";
import { useState } from "react";
import { Spinner } from "@/components/pending";
import { DangerCard } from "@/components/settings/danger-card";
import { SettingsTab } from "@/components/settings/layout";
import { useAction } from "@/lib/api/action";
import { queries } from "@/lib/api/queries";
import { pluralize, toSentence } from "@/lib/text";
import { deleteService, moveService } from "../../../changes";
import { useDeployments, useService, useServiceCrumbs } from "../../frame";

export const ServiceDangerView = () => {
  const service = useService();
  const deployments = useDeployments().length;
  useServiceCrumbs(
    { label: "Settings", href: `/services/${service.id}/settings` },
    { label: "Danger zone" }
  );
  const remove = useAction({
    run: () => deleteService(service.id),
    done: () => ({
      notice: "Service deleted. Meridian removes it from every node it ran on.",
      to: `/projects/${service.project.id}`
    }),
    alert: true
  });
  const gone = [
    pluralize(service.variables_count, "variable"),
    // The list holds the newest 50 at most, so past that it can't count.
    deployments < 50 ? pluralize(deployments, "deployment") : "its deployments"
  ];
  return (
    <SettingsTab title="Danger zone">
      <MoveCard />
      <DangerCard
        id="delete"
        title="Delete service"
        what={`Delete ${service.name}`}
        detail={
          <>
            Stops its containers
            {service.nodes.length > 0 &&
              ` on ${toSentence(service.nodes.map((n) => n.name))}`}
            {service.domains.length > 0 &&
              `, stops serving ${toSentence(service.domains)}`}
            , and deletes {toSentence(gone)}. This can&apos;t be undone.
          </>
        }
        confirm={`Delete ${service.name}?`}
        confirmDetail="Meridian removes it from its nodes, and its deployments and variables are gone. This can't be undone."
        typeToConfirm={service.name}
        button="Delete service"
        pending={remove.isPending || remove.isSuccess}
        onConfirm={() => remove.mutate()}
      />
    </SettingsTab>
  );
};

const MoveCard = () => {
  const service = useService();
  const projects = useQuery(queries.projects());
  const others = (projects.data?.projects ?? []).filter(
    (p) => p.id !== service.project.id
  );
  const [to, setTo] = useState("");
  const target = others.find((p) => p.id === to);
  const move = useAction({
    run: () => moveService(service.id, to),
    done: () => {
      // It is the service's own project now, so it leaves the list.
      setTo("");
      return { notice: `${service.name} moved to ${target?.name}.` };
    },
    alert: true
  });
  const privateName = `${service.name}.meridian.internal`;
  return (
    <DangerCard
      id="move"
      title="Move service"
      what={`Move ${service.name} to another project`}
      detail={
        <>
          Its containers restart on that project&apos;s network: services in{" "}
          {service.project.name} can no longer reach {privateName}, and services
          there can. Its domains, variables, volume and deployments go with it.
        </>
      }
      confirm={`Move ${service.name} to ${target?.name ?? "another project"}?`}
      confirmDetail={`Its containers restart, and only services in ${target?.name ?? "that project"} can reach ${privateName}.`}
      button="Move service"
      pending={move.isPending || target === undefined}
      onConfirm={() => move.mutate()}
    >
      <div className="mb-4">
        {projects.data ? (
          others.length > 0 ? (
            <select
              id="move-to"
              aria-label="Project to move it to"
              className="max-w-112"
              value={to}
              onChange={(e) => setTo(e.currentTarget.value)}
            >
              <option value="">Choose a project</option>
              {others.map((p) => (
                <option key={p.id} value={p.id}>
                  {p.name}
                </option>
              ))}
            </select>
          ) : (
            <p className="text-xs text-ink-muted">
              There is no other project to move it to.
            </p>
          )
        ) : (
          <Spinner />
        )}
      </div>
    </DangerCard>
  );
};
