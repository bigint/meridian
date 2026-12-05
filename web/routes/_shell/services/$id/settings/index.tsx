import { createFileRoute, redirect } from "@tanstack/react-router";

// A service's settings open on their first section.
export const Route = createFileRoute("/_shell/services/$id/settings/")({
  beforeLoad: ({ params }) => {
    throw redirect({ to: "/services/$id/settings/source", params });
  }
});
