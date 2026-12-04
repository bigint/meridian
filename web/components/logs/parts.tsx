import { Icon } from "@/components/icon";
import { ButtonLink } from "@/components/ui/button";

// The explorer's address for a query: the project's Observability page with
// the query and range in the URL. Only the query text goes in it.
export const explorerHref = (
  projectId: number,
  query: string,
  range: string
): string => {
  const params = new URLSearchParams({ q: query, range });
  return `/projects/${projectId}/observability?${params.toString()}`;
};

// MQL's quoted value: only " and \ are escaped.
export const quoted = (value: string): string => {
  return `"${value.replace(/[\\"]/g, (c) => `\\${c}`)}"`;
};

// The explorer link, as the logs views show it.
export const ExplorerLink = ({ href }: { href: string }) => {
  return (
    <ButtonLink href={href} size="small">
      <Icon name="search" />
      Open in explorer
    </ButtonLink>
  );
};
