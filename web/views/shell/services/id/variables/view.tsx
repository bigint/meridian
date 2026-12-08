import { useQuery } from "@tanstack/react-query";
import { AutoRefresh } from "@/components/auto-refresh";
import { Pending } from "@/components/pending";
import { queries } from "@/lib/api/queries";
import { useService, useServiceCrumbs } from "../frame";
import { Variables } from "../variables";

export const ServiceVariablesView = () => {
  const service = useService();
  useServiceCrumbs({ label: "Variables" });
  const variables = useQuery(queries.variables(service.id));
  return (
    <>
      <AutoRefresh topics={[`service:${service.id}`]} />
      {variables.data ? (
        <Variables
          service={service}
          vars={variables.data.vars}
          readAt={variables.dataUpdatedAt}
        />
      ) : (
        <Pending queries={[variables]} />
      )}
    </>
  );
};
