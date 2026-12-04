import type { Metadata } from "next";
import { RecordTitle } from "@/components/record-title";
import { ServerDangerView } from "./view";

export const metadata: Metadata = {
  title: "Danger zone · Server settings · Meridian"
};

const ServerDangerPage = () => {
  return (
    <>
      <RecordTitle kind="server" tab="Danger zone" />
      <ServerDangerView />
    </>
  );
};

export default ServerDangerPage;
