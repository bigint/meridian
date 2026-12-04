"use client";

import {
  SettingsFrame,
  type SettingsSection
} from "@/components/settings/layout";
import { useIdParam } from "@/lib/api/page";

// A server's settings sections, each a page of its own; the first opens.
const sections: SettingsSection[] = [
  ["location", "Location", "pin"],
  ["danger", "Danger zone", "trash"]
];

// ServerSettingsFrame is the section nav of a server's settings, beside
// the section on screen.
export const ServerSettingsFrame = ({
  children
}: {
  children: React.ReactNode;
}) => {
  const id = useIdParam();
  return (
    <SettingsFrame
      base={`/servers/${id}/settings`}
      sections={sections}
      label="Server settings sections"
    >
      {children}
    </SettingsFrame>
  );
};
