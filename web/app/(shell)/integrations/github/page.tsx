import { redirect } from "next/navigation";

// Every key is on Integrations now.
export default function Page(): never {
  redirect("/integrations");
}
