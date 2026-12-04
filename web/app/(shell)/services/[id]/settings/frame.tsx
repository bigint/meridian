"use client";

import { AutoRefresh } from "@/components/auto-refresh";
import {
  SettingsFrame,
  type SettingsSection
} from "@/components/settings/layout";
import { useIdParam } from "@/lib/api/page";

// A service's settings sections, each a page of its own, in Railway's
// order; the first opens.
const sections: SettingsSection[] = [
  ["source", "Source", "git_host"],
  ["build", "Build", "build"],
  ["networking", "Networking", "traffic"],
  ["domains", "Domains", "globe"],
  ["deploy", "Deploy", "deploying"],
  ["danger", "Danger zone", "trash"]
];

// ServiceSettingsFrame is the section nav of a service's settings, beside
// the section on screen. Saving a staged section stages it, and the banner
// above deploys what is staged.
export const ServiceSettingsFrame = ({
  children
}: {
  children: React.ReactNode;
}) => {
  const id = useIdParam();
  return (
    <SettingsFrame
      base={`/services/${id}/settings`}
      sections={sections}
      label="Service settings sections"
      note="Changes to Source, Build, Networking and Deploy are staged until the next deploy. Domains apply at once."
    >
      <AutoRefresh />
      {children}
    </SettingsFrame>
  );
};
