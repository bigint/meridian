"use client";

import { useQuery } from "@tanstack/react-query";
import { fleetHost } from "@/components/servers/stats";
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

// The fleet's figures now. They come from the fleet itself, never from
// adding up the (at most 10) servers the split keeps, and from its newest
// whole step, so they don't dip while some servers' rows are still due.
export const useFleetHost = () => {
  const { data } = useQuery(
    queries.historySeries({
      scope: "fleet",
      metrics: "cpu_percent,cpu,memory_percent,memory,disk_used",
      range: "1h"
    })
  );
  return fleetHost(data);
};

// How many servers a history split by server keeps.
export const TOP_SERVERS = 10;
