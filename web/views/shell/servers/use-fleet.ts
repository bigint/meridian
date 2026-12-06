import { useQuery } from "@tanstack/react-query";
import { queries } from "@/lib/api/queries";

// Each server's figures over the last hour. by=server keeps the 10 busiest
// servers; the rest have no line.
export const useServersNow = () => {
  return useQuery(
    queries.historySeries({
      scope: "fleet",
      metrics: "cpu_percent,cpu,memory_percent,memory,load1,disk_used",
      by: "server",
      range: "1h"
    })
  );
};

// How many servers a history split by server keeps.
export const TOP_SERVERS = 10;
