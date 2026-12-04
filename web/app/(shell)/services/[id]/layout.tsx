import { ServiceFrame } from "./frame";

// One service's pages: its header and tabs around each.
const ServiceLayout = ({ children }: { children: React.ReactNode }) => {
  return <ServiceFrame>{children}</ServiceFrame>;
};

export default ServiceLayout;
