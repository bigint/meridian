import { AutoRefresh } from "@/components/auto-refresh";
import { ServiceMetrics } from "@/components/service/metrics";
import { useService, useServiceCrumbs } from "../frame";

export const ServiceMetricsView = () => {
  const service = useService();
  useServiceCrumbs({ label: "Metrics" });
  return (
    <>
      <AutoRefresh topics={[`service:${service.id}`]} />
      <ServiceMetrics serviceId={service.id} />
    </>
  );
};
