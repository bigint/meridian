"use client";

import { useQuery } from "@tanstack/react-query";
import { useIdParam } from "@/lib/api/page";
import { queries } from "@/lib/api/queries";
import { titleOf, useDocumentTitle } from "@/lib/use-document-title";

type Kind = "service" | "server" | "project";

// The record's name, from the read its page makes anyway (the same cache
// key, so no second request).
const useName = (kind: Kind, id: string): string | undefined => {
  const service = useQuery({
    ...queries.service(id),
    enabled: kind === "service"
  });
  const server = useQuery({
    ...queries.server(id),
    enabled: kind === "server"
  });
  const project = useQuery({
    ...queries.project(id),
    enabled: kind === "project"
  });
  if (kind === "service") return service.data?.name;
  if (kind === "server") return server.data?.short_name;
  return project.data?.name;
};

const KINDS: Record<Kind, string> = {
  service: "Service",
  server: "Server",
  project: "Project"
};

// RecordTitle names the tab after the record the page shows, once it is
// read: "Logs · api · Service · Meridian". The page's metadata title
// stands until then (the server never reads the API). Pages render it
// beside their view.
export const RecordTitle = ({ kind, tab }: { kind: Kind; tab?: string }) => {
  const name = useName(kind, useIdParam());
  useDocumentTitle(name ? titleOf(tab, name, KINDS[kind]) : null);
  return null;
};

// DeploymentTitle names a deployment's tab after its commit and service:
// "Deploy 4f2c1a9 · api · Meridian".
export const DeploymentTitle = () => {
  const id = useIdParam();
  const read = useQuery(queries.buildLog(id));
  const deployment = read.data?.deployment;
  const owner = useQuery({
    ...queries.service(deployment?.service_id ?? ""),
    enabled: deployment !== undefined
  });
  const what = deployment?.commit_sha
    ? `Deploy ${deployment.commit_sha.slice(0, 7)}`
    : `Deployment ${id}`;
  useDocumentTitle(
    deployment && owner.data ? titleOf(what, owner.data.name) : null
  );
  return null;
};
