import { useQuery } from "@tanstack/react-query";
import { queries } from "@/lib/api/queries";

// One read shared by the sidebar, Overview and Servers, so they agree and ask once.
const fleetHour = () =>
  queries.historySeries({
    scope: "fleet",
    metrics: "cpu_percent,cpu,memory_percent,memory,disk_used",
    range: "1h"
  });

export const useFleetHour = () => {
  const { data } = useQuery(fleetHour());
  return data;
};

export const useFleetHourRead = () => {
  return useQuery(fleetHour());
};
