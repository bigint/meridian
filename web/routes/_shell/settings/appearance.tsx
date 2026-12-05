import { createFileRoute, redirect } from "@tanstack/react-router";

// The theme is chosen in the account menu now.
export const Route = createFileRoute("/_shell/settings/appearance")({
  beforeLoad: () => {
    throw redirect({ to: "/settings/account" });
  }
});
