import { createFileRoute } from "@tanstack/react-router";
import { ShellNotFound } from "@/components/route-states";

// Any address under the shell that no page answers: the shell's not-found
// page, the same one a missing record shows.
export const Route = createFileRoute("/_shell/$")({
  component: ShellNotFound
});
