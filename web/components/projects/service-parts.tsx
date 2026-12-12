import type { IconName } from "@/components/icon";
import type { ServiceSummary } from "./data";

export const serviceIcon = (service: ServiceSummary): IconName => {
  if (service.volume) return "database";
  return service.source.kind === "image" ? "image" : "repo";
};
