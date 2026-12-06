import { PinnedImage } from "@/components/deployment/image";
import { DeploymentStatus } from "@/components/deployment-status";
import { Icon } from "@/components/icon";
import { Link } from "@/components/link";
import { PageHeader } from "@/components/page";
import { type Deployment, shownStatus } from "@/components/service/deployment";
import { NodeLinks } from "@/components/service/node-links";
import { Button } from "@/components/ui/button";
import { NoValue } from "@/components/ui/text";
import { useAction } from "@/lib/api/action";
import type { components } from "@/lib/api/schema";
import { pluralize } from "@/lib/text";
import { deployLatest, redeploy } from "../changes";

type Service = components["schemas"]["ServiceDetail"];

// Where the running code comes from: "acme/storefront · main · a41f9c2", or
// the image, its digest cut short with the whole reference as its tooltip.
const Origin = ({
  service,
  active
}: {
  service: Service;
  active: Deployment | null;
}) => {
  const { source } = service.settings;
  if (source.kind === "repo") {
    const parts = [source.repo, source.branch];
    if (active?.commit_sha) parts.push(active.commit_sha.slice(0, 7));
    return (
      <span className="font-mono">{parts.filter(Boolean).join(" · ")}</span>
    );
  }
  const image = active?.image || source.image;
  return image ? <PinnedImage image={image} /> : <NoValue />;
};

// A service's title line and its actions.
export const ServiceHeader = ({
  service,
  deployments
}: {
  service: Service;
  deployments: Deployment[];
}) => {
  const activeId = service.active?.id ?? null;
  const newest = deployments[0];
  // The newest deployment while one runs or failed; else the active one.
  const status = newest ? shownStatus(newest, activeId) : null;
  const again = useAction({
    run: () => redeploy(service.id),
    done: (deployment) => ({ to: `/deployments/${deployment.id}` }),
    alert: true
  });
  const latest = useAction({
    run: () => deployLatest(service.id),
    done: ({ deployment, started }) =>
      started
        ? { to: `/deployments/${deployment.id}` }
        : { notice: "Already running the newest image. Nothing to pull." },
    alert: true
  });
  const { source } = service.settings;
  const repo = source.kind === "repo";
  // An image by digest never changes: there is nothing newer to pull.
  const pullable = !repo && !source.image?.includes("@");
  // Leaving for the new deployment: no second click meanwhile.
  const leaving = again.isSuccess || latest.data?.started === true;
  const busy = leaving || again.isPending || latest.isPending;

  return (
    <PageHeader
      title={service.name}
      icon={service.settings.source.kind}
      badge={<DeploymentStatus status={status} />}
      meta={
        <>
          <span>
            in{" "}
            <Link href={`/projects/${service.project.id}`}>
              {service.project.name}
            </Link>
          </span>
          {service.domain && (
            <a
              href={`https://${service.domain}`}
              rel="noreferrer"
              target="_blank"
            >
              {service.domain}
            </a>
          )}
          {service.nodes.length > 0 && (
            <span>
              on{" "}
              {service.nodes.length > 3 ? (
                pluralize(service.nodes.length, "node")
              ) : (
                <NodeLinks nodes={service.nodes} />
              )}
            </span>
          )}
          <Origin service={service} active={service.active} />
        </>
      }
    >
      {/* With changes staged, the pending banner's Deploy changes is the
          one way to deploy: these would ship the saved variables but not
          the staged settings. */}
      {service.pending_changes === 0 && (
        <>
          {(repo || pullable) && (
            <Button
              type="button"
              disabled={busy}
              onClick={() => latest.mutate()}
            >
              <Icon name={repo ? "repo" : "image"} />
              {repo ? "Deploy latest commit" : "Pull latest image"}
            </Button>
          )}
          <Button
            type="button"
            variant="primary"
            disabled={busy}
            onClick={() => again.mutate()}
          >
            <Icon name="deploying" />
            Redeploy
          </Button>
        </>
      )}
    </PageHeader>
  );
};
