import type { Metadata } from "next";
import { RecordTitle } from "@/components/record-title";
import { ServerView } from "./view";

export const metadata: Metadata = { title: "Server · Meridian" };

const ServerPage = () => {
  return (
    <>
      <RecordTitle kind="server" />
      <ServerView />
    </>
  );
};

export default ServerPage;
