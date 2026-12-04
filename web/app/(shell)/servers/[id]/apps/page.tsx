import type { Metadata } from "next";
import { RecordTitle } from "@/components/record-title";
import { ServerAppsView } from "./view";

export const metadata: Metadata = { title: "Services · Server · Meridian" };

const ServerAppsPage = () => {
  return (
    <>
      <RecordTitle kind="server" tab="Services" />
      <ServerAppsView />
    </>
  );
};

export default ServerAppsPage;
