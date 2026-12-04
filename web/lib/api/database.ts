import { api, done } from "./client";
import type { components } from "./schema";

type Retention = components["schemas"]["RetentionInput"];

// putRetention saves how many days events and metrics are kept (1-365).
export const putRetention = (body: Retention): Promise<void> => {
  return done(api.PUT("/api/database/retention", { body }));
};

// deleteHistory empties Meridian's tables in ClickHouse. confirm must be
// "meridian". Answers 503 E_HISTORY_UNAVAILABLE as the history reads do.
export const deleteHistory = (confirm: string): Promise<void> => {
  return done(api.DELETE("/api/database/history", { body: { confirm } }));
};
