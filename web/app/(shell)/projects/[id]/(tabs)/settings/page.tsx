import { redirect } from "next/navigation";

// A project's settings open on their first section.
const ProjectSettingsPage = async ({
  params
}: {
  params: Promise<{ id: string }>;
}): Promise<never> => {
  const { id } = await params;
  redirect(`/projects/${id}/settings/general`);
};

export default ProjectSettingsPage;
