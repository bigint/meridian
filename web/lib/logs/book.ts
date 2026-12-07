import type { components } from "@/lib/api/schema";

export type Notice = "refused" | "dropped" | "ended";

export type Batch = components["schemas"]["LiveBatch"];
