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
