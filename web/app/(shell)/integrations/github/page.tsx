import { redirect } from "next/navigation";

// GitHub is a Settings tab now.
const Page = (): never => {
  redirect("/settings/github");
};

export default Page;
