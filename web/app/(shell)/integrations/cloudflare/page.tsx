import { redirect } from "next/navigation";

// Cloudflare is a Settings tab now.
const Page = (): never => {
  redirect("/settings/cloudflare");
};

export default Page;
