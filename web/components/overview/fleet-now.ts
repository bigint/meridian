"use client";

import { useQuery } from "@tanstack/react-query";
import { queries } from "@/lib/api/queries";
import { type FleetNow, fleetNow } from "./figures";

// The fleet's CPU and memory now, from the last hour of history (fleetNow):
// the one read the sidebar and the Overview share, so they show the same
// figures. Null while it loads, and while history is off or ClickHouse
// isn't answering.
export const useFleetNow = (): FleetNow | null => {
  const { data } = useQuery(
    queries.historySeries({
      scope: "fleet",
      metrics: "cpu_percent,memory,memory_percent",
      range: "1h"
    })
  );
  return fleetNow(data);
};
