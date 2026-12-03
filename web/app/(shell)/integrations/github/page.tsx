import { redirect } from "next/navigation";

// GitHub is a Settings tab now.
export default function Page(): never {
  redirect("/settings/github");
}
