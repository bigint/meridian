import { createFileRoute, redirect } from "@tanstack/react-router";

// A server's settings open on their first section.
export const Route = createFileRoute("/_shell/servers/$id/settings/")({
  beforeLoad: ({ params }) => {
    throw redirect({ to: "/servers/$id/settings/location", params });
  }
});
