import { createFileRoute, redirect } from "@tanstack/react-router";

export const Route = createFileRoute("/_shell/servers/$id/settings/")({
  beforeLoad: ({ params }) => {
    throw redirect({ to: "/servers/$id/settings/location", params });
  }
});
