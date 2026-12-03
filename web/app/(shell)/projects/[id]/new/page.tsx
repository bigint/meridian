import type { Metadata } from "next";
import { NewServiceView } from "./view";

export const metadata: Metadata = { title: "Add service · Meridian" };

const NewServicePage = () => {
  return <NewServiceView />;
};

export default NewServicePage;
