import { SettingsTab } from "@/components/settings/layout";
import { useService, useServiceCrumbs } from "../../frame";
import { Domains } from "./domains";

export const ServiceDomainsView = () => {
  const service = useService();
  useServiceCrumbs(
    { label: "Settings", href: `/services/${service.id}/settings` },
    { label: "Domains" }
  );
  return (
    <SettingsTab title="Domains">
      <Domains service={service} />
    </SettingsTab>
  );
};
