"use client";

import {
  SettingsFrame,
  type SettingsSection
} from "@/components/settings/layout";
import { useIdParam } from "@/lib/api/page";

// A project's settings sections, each a page of its own; the first opens.
const sections: SettingsSection[] = [
  ["general", "General", "projects"],
  ["danger", "Danger zone", "trash"]
];

// ProjectSettingsFrame is the section nav of a project's settings, beside
// the section on screen.
export const ProjectSettingsFrame = ({
  children
}: {
  children: React.ReactNode;
}) => {
  const id = useIdParam();
  return (
    <SettingsFrame
      base={`/projects/${id}/settings`}
      sections={sections}
      label="Project settings sections"
    >
      {children}
    </SettingsFrame>
  );
};
