import type { Metadata } from "next";
import { PageHeader } from "@/components/page";
import { ButtonLink } from "@/components/ui/button";
import { JoinForm } from "./join-form";

export const metadata: Metadata = { title: "Add server · Meridian" };

const AddServerPage = () => {
  return (
    <div data-wide="" className="flex flex-col gap-5">
      <PageHeader
        title="Add server"
        meta="Any Linux machine can join. Pick what the server does, then run one command on it. It installs Docker if needed, joins the mesh and starts reporting."
      >
        <ButtonLink href="/servers">Cancel</ButtonLink>
      </PageHeader>
      <JoinForm />
    </div>
  );
};

export default AddServerPage;
