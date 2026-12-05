import { createFileRoute, redirect } from "@tanstack/react-router";

// Settings opens on its first tab.
export const Route = createFileRoute("/_shell/settings/")({
  beforeLoad: () => {
    throw redirect({ to: "/settings/account" });
  }
});
