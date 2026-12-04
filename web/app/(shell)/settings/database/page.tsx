import type { Metadata } from "next";
import { DatabaseView } from "./view";

export const metadata: Metadata = {
  title: "Database · Settings · Meridian"
};

const SettingsDatabasePage = () => {
  return <DatabaseView />;
};

export default SettingsDatabasePage;
