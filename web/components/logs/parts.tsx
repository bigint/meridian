import { Icon } from "@/components/icon";
import { ButtonLink } from "@/components/ui/button";

// The explorer link, as the logs views show it.
export const ExplorerLink = ({ href }: { href: string }) => {
  return (
    <ButtonLink href={href} size="small">
      <Icon name="search" />
      Open in explorer
    </ButtonLink>
  );
};
