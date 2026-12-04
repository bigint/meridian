import type { IconName } from "@/components/icon";
import type { components } from "@/lib/api/schema";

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
  agent_token: "Agent tokens",
  variables: "Variables",
  integration: "Integrations",
  observability: "Observability",
  settings: "Settings",
  user: "Account"
};

// The kinds the filter offers, in the order it lists them.
export const KINDS = Object.keys(LABELS);

export const kindLabel = (kind: string): string => {
  if (LABELS[kind]) return LABELS[kind];
  const words = kind.replaceAll("_", " ");
  return words.charAt(0).toUpperCase() + words.slice(1);
};

const ICONS: Record<string, IconName> = {
  deployment: "deploying",
  service: "apps",
  project: "projects",
  server: "servers",
  agent_token: "agents",
  variables: "secrets",
  integration: "integration",
  observability: "logs",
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
    case "Deployment":
      return id ? `/deployments/${id}` : null;
    case "AgentToken":
      return "/agents";
    default:
      return null;
  }
};
