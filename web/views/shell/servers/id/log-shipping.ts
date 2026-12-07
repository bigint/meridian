import type { components } from "@/lib/api/schema";

type Shipping = components["schemas"]["LogShipping"];

// Quiet isn't trouble: logs come only when something prints.
export const sourceTrouble = (source: Shipping | null): boolean => {
  return (
    source !== null &&
    (Boolean(source.last_error) || source.rows_dropped_1h > 0)
  );
};
