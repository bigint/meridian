import { useQuery } from "@tanstack/react-query";
import { useCrumbs } from "@/components/crumbs";
import { Pending } from "@/components/pending";
import { AboutCard } from "@/components/settings/about";
import { SettingsTab } from "@/components/settings/layout";
import { queries } from "@/lib/api/queries";

export const AboutView = () => {
  useCrumbs([
    { label: "Settings", href: "/settings" },
    { label: "About", href: "/settings/about" }
  ]);
  const session = useQuery(queries.session());
  return (
    <SettingsTab title="About">
      {session.data ? (
        <AboutCard version={session.data.version} />
      ) : (
        <Pending queries={[session]} />
      )}
    </SettingsTab>
  );
};
