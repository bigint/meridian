import type { Tone } from "@/components/ui/tone";
import type { components } from "@/lib/api/schema";

export type ServerSummary = components["schemas"]["ServerSummary"];
export type Token = components["schemas"]["AgentTokenInfo"];

// How a server's agent stands.
export type AgentStatus = "reporting" | "silent" | "never";

export const statusOf = (server: ServerSummary): AgentStatus => {
  if (server.stale) return "silent";
  if (server.reporting) return "reporting";
  return server.last_seen_at ? "silent" : "never";
};

// How each status shows: its dot's tone and its word.
export const agentLook: Record<AgentStatus, { tone: Tone; label: string }> = {
  reporting: { tone: "ok", label: "Reporting" },
  silent: { tone: "warn", label: "Silent" },
  never: { tone: "mute", label: "Never reported" }
};
