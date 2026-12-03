import { redirect } from "next/navigation";

// Cloudflare is a Settings tab now.
export default function Page(): never {
  redirect("/settings/cloudflare");
}
