import { del, put } from "./client";
import type { RetentionInput } from "./types";

export const putRetention = (body: RetentionInput): Promise<void> => {
  return put("/api/database/retention", body);
};

export const deleteHistory = (): Promise<void> => {
  return del("/api/database/history");
};
