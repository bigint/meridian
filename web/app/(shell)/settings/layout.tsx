import { SettingsFrame } from "@/components/settings/layout";

// Settings: the section nav around every section, each section a page of
// its own.
const SettingsLayout = ({ children }: { children: React.ReactNode }) => {
  return <SettingsFrame>{children}</SettingsFrame>;
};

export default SettingsLayout;
