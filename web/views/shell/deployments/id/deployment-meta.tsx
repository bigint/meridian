import { Link } from "@/components/link";
import { TimeAgo } from "@/components/page";
import type { Deployment } from "@/components/service/deployment";
import { Truncate } from "@/components/ui/text";
import type { components } from "@/lib/api/schema";

export const DeploymentMeta = ({
  d,
  service
}: {
  d: Deployment;
  service: components["schemas"]["ServiceDetail"];
}) => {
  return (
    <>
      <span>
        of <Link href={`/services/${service.id}`}>{service.name}</Link> in{" "}
        <Link href={`/projects/${service.project.id}`}>
          {service.project.name}
        </Link>
      </span>
      {d.commit_sha && (
        <span className="font-mono">{d.commit_sha.slice(0, 7)}</span>
      )}
      {d.commit_message && (
        <Truncate text={d.commit_message} lines={2} className="max-w-prose" />
      )}
      <span>
        made <TimeAgo time={d.created_at} />
      </span>
    </>
  );
};
