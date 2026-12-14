import { createFileRoute } from "@tanstack/react-router";
import { PageHeader } from "@/components/page";
import { Alert } from "@/components/ui/alert";
import { ButtonLink } from "@/components/ui/button";
import { can, useRole } from "@/lib/role";
import { JoinForm } from "@/views/shell/servers/add/join-form";

const Page = () => {
  const admin = can(useRole(), "admin");
  return (
    <div data-wide="" className="flex flex-col gap-5">
      <PageHeader
        title="Add server"
        meta="A server, VM or LXC container running Ubuntu 22.04 or 24.04, or Debian 12 or 13, can join. Pick what the server does, then run one command on it as root. It installs Docker if needed, joins Meridian and starts reporting."
      >
        <ButtonLink href="/servers">Cancel</ButtonLink>
      </PageHeader>
      {admin ? (
        <JoinForm />
      ) : (
        <Alert tone="info">
          <p>Only an Admin or an Owner can add a server.</p>
        </Alert>
      )}
    </div>
  );
};

export const Route = createFileRoute("/_shell/servers/add")({
  staticData: { title: "Add server · Meridian" },
  component: Page
});
