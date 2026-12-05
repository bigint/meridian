import { createFileRoute } from "@tanstack/react-router";
import { ShellNotFound } from "@/components/route-states";
import { AccountView } from "@/views/shell/settings/account/view";

const Page = () => {
  return <AccountView />;
};

export const Route = createFileRoute("/_shell/settings/account")({
  staticData: { title: "Account · Settings · Meridian" },
  component: Page,
  notFoundComponent: ShellNotFound
});
