import { ServiceMetrics } from "@/components/service/metrics";
import { useService, useServiceCrumbs } from "../frame";

export const ServiceMetricsView = () => {
  const service = useService();
  useServiceCrumbs("Metrics");
  return <ServiceMetrics serviceId={service.id} />;
};
