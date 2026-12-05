"use client";

import { DangerCard } from "@/components/settings/danger-card";
import { SettingsTab } from "@/components/settings/layout";
import { useAction } from "@/lib/api/action";
import { pluralize, toSentence } from "@/lib/text";
import { deleteService } from "../../../changes";
import { useDeployments, useService, useServiceCrumbs } from "../../frame";

// A service's settings · Danger zone: deleting it.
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
