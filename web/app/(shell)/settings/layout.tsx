import { SettingsFrame } from "@/components/settings/layout";

// Settings: the section nav around every section, each section a page of
// its own.
export default function SettingsLayout({
  children
}: {
  children: React.ReactNode;
}) {
  return <SettingsFrame>{children}</SettingsFrame>;
}
