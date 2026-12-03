import type { Metadata } from "next";
import { AgentsView } from "./view";

export const metadata: Metadata = { title: "Agents · Meridian" };

const AgentsPage = () => {
  return <AgentsView />;
};

export default AgentsPage;
