import { redirect } from "next/navigation";

// A server's settings open on their first section.
const ServerSettingsPage = async ({
  params
}: {
  params: Promise<{ id: string }>;
}): Promise<never> => {
  const { id } = await params;
  redirect(`/servers/${id}/settings/location`);
};

export default ServerSettingsPage;
