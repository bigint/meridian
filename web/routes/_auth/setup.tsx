import { createFileRoute } from "@tanstack/react-router";
import { FirstRun } from "@/views/auth/forms";

export const Route = createFileRoute("/_auth/setup")({
  staticData: { title: "Welcome · Meridian" },
  component: FirstRun
});
