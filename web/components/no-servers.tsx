"use client";

import { useQuery } from "@tanstack/react-query";
import { useCrumbs } from "@/components/crumbs";
import { Icon } from "@/components/icon";
import { EmptyPage } from "@/components/page";
import { Pending } from "@/components/pending";
import { ButtonLink } from "@/components/ui/button";
import { queries } from "@/lib/api/queries";

// Stands in for a page of figures until the first server is added: with
// nothing to measure, its tiles and charts would only show zeros. The page
// itself, and every read it makes, waits until there is a server.
export const ServersGate = ({
  title,
  href,
  children
}: {
  title: string;
  href: string;
  children: React.ReactNode;
}) => {
  const read = useQuery(queries.servers({}));
  if (!read.data) return <Pending queries={[read]} />;
  if (read.data.servers.length > 0) return children;
  return <NoServers title={title} href={href} />;
};

const NoServers = ({ title, href }: { title: string; href: string }) => {
  useCrumbs([{ label: title, href }]);
  return (
    <EmptyPage
      title="No servers yet"
      icon="servers"
      action={
        <ButtonLink href="/servers/add" variant="primary">
          <Icon name="plus" /> Add server
        </ButtonLink>
      }
    >
      Add a server and its agent starts reporting. Figures show up here once it
      does.
    </EmptyPage>
  );
};
