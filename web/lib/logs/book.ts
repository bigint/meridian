// What a log stream sends: one container's batch of lines, or word of what
// became of it. components/logs/ keeps and draws them.

import type { components } from "@/lib/api/schema";

// What the viewer writes itself about a source: logs off on its agent,
// refused, lines dropped, or its container stopped.
export type Notice = "off" | "refused" | "dropped" | "ended";

export type Batch = components["schemas"]["LiveBatch"];
