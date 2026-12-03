import { Badge } from "@/components/page";
import type { Tone } from "@/components/ui/tone";

// Each status is a symbol and a word as well as a tint, so colour is never
// the only cue.
const looks: Record<string, { tone: Tone; text: string }> = {
  queued: { tone: "mute", text: "… Queued" },
  building: { tone: "info", text: "↻ Building" },
  deploying: { tone: "info", text: "↑ Deploying" },
  active: { tone: "ok", text: "✓ Active" },
  failed: { tone: "bad", text: "✕ Failed" },
  crashed: { tone: "bad", text: "✕ Crashed" },
  cancelled: { tone: "mute", text: "– Cancelled" },
  removed: { tone: "mute", text: "Removed" }
};

// A deployment's status as a badge; "No deploys yet" when there is none.
export const DeploymentStatus = ({ status }: { status: string | null }) => {
  if (!status) return <Badge>No deploys yet</Badge>;
  const look = looks[status] ?? { tone: "mute" as Tone, text: status };
  return <Badge tone={look.tone}>{look.text}</Badge>;
};

// Whether a deployment of this status can still be cancelled.
export const cancellable = (status: string): boolean => {
  return status === "queued" || status === "building";
};
