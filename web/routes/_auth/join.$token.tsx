import { createFileRoute } from "@tanstack/react-router";
import { LinkPage } from "@/views/auth/link";

const Join = () => {
  const { token } = Route.useParams();
  return <LinkPage token={token} />;
};

export const Route = createFileRoute("/_auth/join/$token")({
  staticData: { title: "Join · Meridian" },
  component: Join
});
