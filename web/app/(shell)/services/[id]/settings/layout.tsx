import { ServiceSettingsFrame } from "./frame";

// A service's settings: the section nav around every section.
const ServiceSettingsLayout = ({ children }: { children: React.ReactNode }) => {
  return <ServiceSettingsFrame>{children}</ServiceSettingsFrame>;
};

export default ServiceSettingsLayout;
