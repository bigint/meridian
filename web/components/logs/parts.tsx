import { Icon } from "@/components/icon";
import { ButtonLink } from "@/components/ui/button";

export const ExplorerLink = ({ href }: { href: string }) => {
  return (
    <ButtonLink href={href} size="small">
      <Icon name="search" />
      Open in explorer
    </ButtonLink>
  );
};
