import { useQuery } from "@tanstack/react-query";
import { useCrumbs } from "@/components/crumbs";
import { Icon } from "@/components/icon";
import { EmptyPage } from "@/components/page";
import { Pending } from "@/components/pending";
import { ButtonLink } from "@/components/ui/button";
import { queries } from "@/lib/api/queries";
import { can, useRole } from "@/lib/role";

// With no servers, tiles and charts would only show zeros.
export const ServersGate = ({
  title,
  href,
  children
}: {
  title: string;
  href: string;
  children: React.ReactNode;
}) => {
  const read = useQuery(queries.servers());
  if (!read.data) return <Pending queries={[read]} />;
  if (read.data.servers.length > 0) return children;
  return <NoServers title={title} href={href} />;
};

const NoServers = ({ title, href }: { title: string; href: string }) => {
  useCrumbs([{ label: title, href }]);
  const admin = can(useRole(), "admin");
  return (
    <EmptyPage
      title="No servers yet"
      icon="servers"
      action={
        admin ? (
          <ButtonLink href="/servers/add" variant="primary">
            <Icon name="plus" /> Add server
          </ButtonLink>
        ) : undefined
      }
    >
      Add a server and its agent starts reporting. Figures show up here once it
      does.
    </EmptyPage>
  );
};
