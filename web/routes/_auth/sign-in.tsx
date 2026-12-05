import { createFileRoute } from "@tanstack/react-router";
import { SignIn } from "@/views/auth/forms";

const Page = () => {
  return <SignIn />;
};

export const Route = createFileRoute("/_auth/sign-in")({
  staticData: { title: "Sign in · Meridian" },
  component: Page
});
