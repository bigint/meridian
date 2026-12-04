import { ProjectFrame } from "@/components/projects/frame";

// One project's pages: its header and tabs around each. Adding a service
// is a page of its own, outside them.
const ProjectLayout = ({ children }: { children: React.ReactNode }) => {
  return <ProjectFrame>{children}</ProjectFrame>;
};

export default ProjectLayout;
