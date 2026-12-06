import { Link } from "@/components/link";
import type { components } from "@/lib/api/schema";

type Node = components["schemas"]["NamedRef"];

// NodeLinks names the nodes a service runs on, each a link to its server,
// in a list joined with commas.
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
