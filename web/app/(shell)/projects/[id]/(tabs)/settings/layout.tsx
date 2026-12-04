import { ProjectSettingsFrame } from "./frame";

// A project's settings: the section nav around every section.
const ProjectSettingsLayout = ({ children }: { children: React.ReactNode }) => {
  return <ProjectSettingsFrame>{children}</ProjectSettingsFrame>;
};

export default ProjectSettingsLayout;
