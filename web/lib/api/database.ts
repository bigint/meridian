import { del, put } from "./client";
import type { DeleteHistoryInput, RetentionInput } from "./types";

type Retention = RetentionInput;

export const putRetention = (body: Retention): Promise<void> => {
  return put("/api/database/retention", body satisfies RetentionInput);
};

export const deleteHistory = (confirm: string): Promise<void> => {
  return del("/api/database/history", { confirm } satisfies DeleteHistoryInput);
};
