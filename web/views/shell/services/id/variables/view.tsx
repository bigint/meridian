import { useQuery } from "@tanstack/react-query";
import { Pending } from "@/components/pending";
import { queries } from "@/lib/api/queries";
import { useService, useServiceCrumbs } from "../frame";
import { Variables } from "../variables";

export const ServiceVariablesView = () => {
  const service = useService();
  useServiceCrumbs("Variables");
  const variables = useQuery(queries.variables(service.id));
  return variables.data ? (
    <Variables
      service={service}
      vars={variables.data.vars}
      readAt={variables.dataUpdatedAt}
    />
  ) : (
    <Pending queries={[variables]} />
  );
};
