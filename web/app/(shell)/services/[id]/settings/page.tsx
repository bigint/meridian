import { redirect } from "next/navigation";

// A service's settings open on their first section.
const ServiceSettingsPage = async ({
  params
}: {
  params: Promise<{ id: string }>;
}): Promise<never> => {
  const { id } = await params;
  redirect(`/services/${id}/settings/source`);
};

export default ServiceSettingsPage;
