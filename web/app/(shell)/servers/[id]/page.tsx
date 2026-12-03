import type { Metadata } from "next";
import { ServerView } from "./view";

export const metadata: Metadata = { title: "Server · Meridian" };

const ServerPage = () => {
  return <ServerView />;
};

export default ServerPage;
