import { Link } from "@/components/link";
import type { NamedRef } from "@/lib/api/types";

type Node = NamedRef;

export const NodeLinks = ({
  nodes,
  className
}: {
  nodes: Node[];
  className?: string;
}) => {
  return (
    <>
      {nodes.map((n, i) => (
        <span key={n.id}>
          {i > 0 && ", "}
          <Link href={`/servers/${n.id}`} className={className}>
            {n.name}
          </Link>
        </span>
      ))}
    </>
  );
};
