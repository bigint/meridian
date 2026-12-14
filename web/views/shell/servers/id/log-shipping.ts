import type { LogShipping } from "@/lib/api/types";

// Quiet isn't trouble: logs come only when something prints.
export const sourceTrouble = (source: LogShipping | null): boolean => {
  return (
    source !== null &&
    (Boolean(source.last_error) || source.rows_dropped_1h > 0)
  );
};
