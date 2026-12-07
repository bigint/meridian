import { api, done } from "./client";
import type { components } from "./schema";

type Retention = components["schemas"]["RetentionInput"];

export const putRetention = (body: Retention): Promise<void> => {
  return done(api.PUT("/api/database/retention", { body }));
};

export const deleteHistory = (confirm: string): Promise<void> => {
  return done(api.DELETE("/api/database/history", { body: { confirm } }));
};
