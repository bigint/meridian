import { Icon } from "@/components/icon";
import { Badge } from "@/components/page";

// The count beside the Agents title: how many agents have gone quiet.
export const SilentBadge = ({ count }: { count: number }) => {
  if (count === 0) return null;
  return (
    <Badge tone="warn">
      <Icon name="stale" />
      {count} silent
    </Badge>
  );
};
