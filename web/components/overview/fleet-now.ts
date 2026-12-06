import { useQuery } from "@tanstack/react-query";
import { queries } from "@/lib/api/queries";

// The fleet's last hour of history: the one read the sidebar, the Overview
// and the Servers page share, so they show the same figures and ask once.
// fleetNow (./figures) and fleetHost (components/servers/stats.ts) take the
// figures now from it. Undefined while it loads, and while ClickHouse isn't
// answering.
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

// The same read, with whether it is still on its way: for a place that keeps
// room for its figures until they come, so they don't push anything when
// they do.
export const useFleetHourRead = () => {
  return useQuery(fleetHour());
};
