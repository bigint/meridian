import type { IconName } from "@/components/icon";
import type { components } from "@/lib/api/schema";
import { sentenceCase } from "@/lib/text";

type EventInfo = components["schemas"]["EventInfo"];

// An action is "kind.what": the kind is what comes before the dot.
export const kindOf = (action: string): string => {
  const dot = action.indexOf(".");
  return dot < 0 ? action : action.slice(0, dot);
};

const LABELS: Record<string, string> = {
  deployment: "Deploys",
  service: "Services",
  project: "Projects",
  server: "Servers",
  join_token: "Join tokens",
  agent_token: "Agent tokens",
  variables: "Variables",
  integration: "Integrations",
  database: "Database",
  settings: "Settings",
  user: "Account"
};

// The kinds the filter offers, in the order it lists them.
export const KINDS = Object.keys(LABELS);

export const kindLabel = (kind: string): string => {
  return LABELS[kind] ?? sentenceCase(kind);
};

// actionLabel is an action as words: "deployment.rolled_back" is
// "Deployment rolled back".
export const actionLabel = (action: string): string => {
  return sentenceCase(action.replaceAll(".", " "));
};

const ICONS: Record<string, IconName> = {
  deployment: "deploying",
  service: "apps",
  project: "projects",
  server: "servers",
  join_token: "servers",
  agent_token: "agents",
  variables: "secrets",
  integration: "integration",
  database: "database",
  settings: "settings",
  user: "user"
};

export const kindIcon = (kind: string): IconName => {
  return ICONS[kind] ?? "activity";
};

// Where an event's subject lives, when it has a page.
export const subjectHref = (event: EventInfo): string | null => {
  const id = event.subject_id;
  switch (event.subject_type) {
    case "Project":
      return id ? `/projects/${id}` : null;
    case "Service":
      return id ? `/services/${id}` : null;
    case "Server":
      return id ? `/servers/${id}` : null;
    case "AgentToken":
      return "/agents";
    default:
      return null;
  }
};
