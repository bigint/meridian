"use client";

import { useQuery } from "@tanstack/react-query";
import { AutoRefresh } from "@/components/auto-refresh";
import { Pending } from "@/components/pending";
import { isStatus } from "@/lib/api/client";
import { queries } from "@/lib/api/queries";
import { useService, useServiceCrumbs } from "../frame";
import { Variables, VariablesNeedKey } from "../variables";

// A service's Variables tab: its values, decrypted only on this page.
export const ServiceVariablesView = () => {
  const service = useService();
  useServiceCrumbs({ label: "Variables" });
  const variables = useQuery(queries.variables(service.id));
  return (
    <>
      <AutoRefresh />
      {isStatus(variables.error, 409) ? (
        <VariablesNeedKey />
      ) : variables.data ? (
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
