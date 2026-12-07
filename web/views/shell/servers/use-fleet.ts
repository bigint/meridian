import { useQuery } from "@tanstack/react-query";
import { queries } from "@/lib/api/queries";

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

export const TOP_SERVERS = 10;
