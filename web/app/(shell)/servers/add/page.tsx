import type { Metadata } from "next";
import { PageHeader } from "@/components/page";
import { Card, CardBody } from "@/components/ui/card";
import { JoinForm } from "./join-form";

export const metadata: Metadata = { title: "Add server · Meridian" };

export default function AddServerPage() {
  return (
    <>
      <PageHeader
        title="Add server"
        meta="Pick what the server does, then run one line on it. It installs Docker if needed, joins the mesh and starts reporting."
      />
      <div className="max-w-2xl">
        <Card>
          <CardBody>
            <JoinForm />
          </CardBody>
        </Card>
      </div>
    </>
  );
}
