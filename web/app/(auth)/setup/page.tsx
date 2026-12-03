import type { Metadata } from "next";
import { FirstRun } from "../forms";

export const metadata: Metadata = { title: "Welcome · Meridian" };

const FirstRunPage = () => {
  return <FirstRun />;
};

export default FirstRunPage;
