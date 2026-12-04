import type { Metadata } from "next";
import { redirect } from "next/navigation";
import { RecordTitle } from "@/components/record-title";
import { ServiceView } from "./view";

export const metadata: Metadata = { title: "Service · Meridian" };

// The tabs that were ?tab= of this page before each had its own.
const moved = new Set(["metrics", "variables", "settings", "logs"]);

const ServicePage = async ({
  params,
  searchParams
}: {
  params: Promise<{ id: string }>;
  searchParams: Promise<{ tab?: string | string[] }>;
}) => {
  const { tab } = await searchParams;
  if (typeof tab === "string" && moved.has(tab)) {
    const { id } = await params;
    redirect(`/services/${id}/${tab}`);
  }
  return (
    <>
      <RecordTitle kind="service" />
      <ServiceView />
    </>
  );
};

export default ServicePage;
