import { createFileRoute } from "@tanstack/react-router";
import { LinkPage } from "@/views/auth/link";

const Reset = () => {
  const { token } = Route.useParams();
  return <LinkPage token={token} />;
};

export const Route = createFileRoute("/_auth/reset/$token")({
  staticData: { title: "Reset password · Meridian" },
  component: Reset
});
