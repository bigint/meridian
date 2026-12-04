import { ServerSettingsFrame } from "./frame";

// A server's settings: the section nav around every section.
const ServerSettingsLayout = ({ children }: { children: React.ReactNode }) => {
  return <ServerSettingsFrame>{children}</ServerSettingsFrame>;
};

export default ServerSettingsLayout;
