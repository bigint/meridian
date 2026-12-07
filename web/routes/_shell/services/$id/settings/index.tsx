import { createFileRoute, redirect } from "@tanstack/react-router";

export const Route = createFileRoute("/_shell/services/$id/settings/")({
  beforeLoad: ({ params }) => {
    throw redirect({ to: "/services/$id/settings/source", params });
  }
});
