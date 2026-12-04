import type { Metadata } from "next";
import { RecordTitle } from "@/components/record-title";
import { ServerLocationView } from "./view";

export const metadata: Metadata = {
  title: "Location · Server settings · Meridian"
};

const ServerLocationPage = () => {
  return (
    <>
      <RecordTitle kind="server" tab="Location" />
      <ServerLocationView />
    </>
  );
};

export default ServerLocationPage;
