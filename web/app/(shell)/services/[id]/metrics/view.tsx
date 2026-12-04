"use client";

import { AutoRefresh } from "@/components/auto-refresh";
import { ServiceMetrics } from "@/components/service/metrics";
import { useService, useServiceCrumbs } from "../frame";

// A service's Metrics tab: its charts over a range.
export const ServiceMetricsView = () => {
  const service = useService();
  useServiceCrumbs({ label: "Metrics" });
  return (
    <>
      <AutoRefresh />
      <ServiceMetrics serviceId={service.id} />
    </>
  );
};
