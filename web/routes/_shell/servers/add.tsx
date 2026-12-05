import { createFileRoute } from "@tanstack/react-router";
import { PageHeader } from "@/components/page";
import { ShellNotFound } from "@/components/route-states";
import { ButtonLink } from "@/components/ui/button";
import { JoinForm } from "@/views/shell/servers/add/join-form";

const Page = () => {
  return (
    <div data-wide="" className="flex flex-col gap-5">
      <PageHeader
        title="Add server"
        meta="A server, VM or Proxmox LXC container running Ubuntu 22.04 or 24.04, or Debian 12 or 13, can join. Pick what the server does, then run one command on it as root. It installs Docker if needed, joins Meridian and starts reporting."
      >
        <ButtonLink href="/servers">Cancel</ButtonLink>
      </PageHeader>
      <JoinForm />
    </div>
  );
};

export const Route = createFileRoute("/_shell/servers/add")({
  staticData: { title: "Add server · Meridian" },
  component: Page,
  notFoundComponent: ShellNotFound
});
