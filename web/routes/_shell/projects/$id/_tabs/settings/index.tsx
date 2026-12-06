import { createFileRoute, redirect } from "@tanstack/react-router";

// A project's settings open on their first section.
export const Route = createFileRoute("/_shell/projects/$id/_tabs/settings/")({
  beforeLoad: ({ params }) => {
    throw redirect({ to: "/projects/$id/settings/general", params });
  }
});
