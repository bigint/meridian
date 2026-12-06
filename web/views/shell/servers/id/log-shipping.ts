import type { components } from "@/lib/api/schema";

type Shipping = components["schemas"]["LogShipping"];

// sourceTrouble says a source needs a look: it has an error, or dropped rows
// in the last hour. One that never shipped is fine, and so is one that is
// only quiet: logs come only when something prints.
export const sourceTrouble = (source: Shipping | null): boolean => {
  return (
    source !== null &&
    (Boolean(source.last_error) || source.rows_dropped_1h > 0)
  );
};
