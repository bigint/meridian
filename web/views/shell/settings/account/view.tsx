import { useQuery } from "@tanstack/react-query";
import { Pending } from "@/components/pending";
import { SettingsTab } from "@/components/settings/layout";
import { queries } from "@/lib/api/queries";
import { AccountCard } from "../forms";

export const AccountView = () => {
  const session = useQuery(queries.session());
  return (
    <SettingsTab title="Account">
      {session.data ? (
        <AccountCard user={session.data.user} />
      ) : (
        <Pending queries={[session]} />
      )}
    </SettingsTab>
  );
};
