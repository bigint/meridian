import { createFileRoute } from "@tanstack/react-router";
import { SignIn } from "@/views/auth/forms";

export const Route = createFileRoute("/_auth/sign-in")({
  staticData: { title: "Sign in · Meridian" },
  component: SignIn
});
