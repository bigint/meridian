import type { Metadata } from "next";
import { RecordTitle } from "@/components/record-title";
import { ServerContainersView } from "./view";

export const metadata: Metadata = { title: "Containers · Server · Meridian" };

const ServerContainersPage = () => {
  return (
    <>
      <RecordTitle kind="server" tab="Containers" />
      <ServerContainersView />
    </>
  );
};

export default ServerContainersPage;
