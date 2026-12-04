import type { Metadata } from "next";
import { ServerDangerView } from "./view";

export const metadata: Metadata = {
  title: "Danger zone · Server settings · Meridian"
};

const ServerDangerPage = () => {
  return <ServerDangerView />;
};

export default ServerDangerPage;
