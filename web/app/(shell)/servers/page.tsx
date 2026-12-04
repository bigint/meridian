import type { Metadata } from "next";
import { ServersGate } from "@/components/no-servers";
import { ServersView } from "./view";

export const metadata: Metadata = { title: "Servers · Meridian" };

const ServersPage = () => {
  return (
    <ServersGate title="Servers" href="/servers">
      <ServersView />
    </ServersGate>
  );
};

export default ServersPage;
