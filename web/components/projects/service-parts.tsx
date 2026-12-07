import { Icon, type IconName } from "@/components/icon";
import { StatusDot } from "@/components/ui/status";
import { isBusy } from "@/lib/states";
import type { ServiceSummary } from "./data";
import { serviceLook } from "./data";

// The picture a service wears: a database for one with a volume, else its
// source's.
export const serviceIcon = (service: ServiceSummary): IconName => {
  if (service.volume) return "database";
  return service.source.kind === "image" ? "image" : "repo";
};

// A service's state where only a mark fits: a spinning one while it
// deploys, else a dot. Both say the state's word to screen readers.
export const StateMark = ({ service }: { service: ServiceSummary }) => {
  const look = serviceLook(service.status);
  if (isBusy(service.status)) {
    return (
      <span
        role="img"
        aria-label={look.word}
        data-tooltip={look.word}
        className="inline-flex text-info"
      >
        <Icon name="spinner" size={14} className="motion-safe:animate-spin" />
      </span>
    );
  }
  return <StatusDot tone={look.tone} label={look.word} />;
};
