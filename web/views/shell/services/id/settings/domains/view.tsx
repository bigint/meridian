import { SettingsTab } from "@/components/settings/layout";
import { useService, useServiceCrumbs } from "../../frame";
import { Domains } from "./domains";

export const ServiceDomainsView = () => {
  const service = useService();
  useServiceCrumbs("Domains");
  return (
    <SettingsTab title="Domains">
      <Domains service={service} />
    </SettingsTab>
  );
};
