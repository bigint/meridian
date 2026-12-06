import { Icon } from "@/components/icon";
import { Link } from "@/components/link";
import { Badge, TimeAgo } from "@/components/page";
import { Card, CardFooter, CardHeader } from "@/components/ui/card";
import { Facts } from "@/components/ui/facts";
import type { components } from "@/lib/api/schema";
import { shortId } from "@/lib/uuid";

type Service = components["schemas"]["ServiceDetail"];

// The steps a value takes, and where this service's stand.
export const HowTheyReach = ({
  service,
  changed
}: {
  service: Service;
  changed: boolean;
}) => {
  const steps = [
    <>
      Saved encrypted in Meridian&apos;s database with{" "}
      <span className="font-mono">MERIDIAN_SECRETS_KEY</span>. Nobody reads them
      back without signing in.
    </>,
    <>A save stages them. The running container keeps its old values.</>,
    <>
      The next deploy hands them to the container as its environment, on every
      server it runs on.
    </>
  ];
  return (
    <Card as="section" aria-labelledby="variables-how">
      <CardHeader id="variables-how" title="How variables reach the service" />
      <div className="flex flex-col gap-3.5 p-4">
        {steps.map((step, i) => (
          <div
            // biome-ignore lint/suspicious/noArrayIndexKey: the steps are fixed
            key={i}
            className="flex gap-2.5"
          >
            <span className="inline-grid size-8 shrink-0 place-items-center rounded-full bg-raised text-xs font-semibold text-ink-muted">
              {i + 1}
            </span>
            <p className="text-xs">{step}</p>
          </div>
        ))}
        <Facts className="text-xs">
          <dt>Key</dt>
          <dd>
            <Badge tone="ok">
              <Icon name="check" />
              Set
            </Badge>
          </dd>
          <dt>Staged</dt>
          <dd>
            {changed ? "Changed since the last deploy" : "Nothing staged"}
          </dd>
          <dt>Last applied</dt>
          <dd>
            {service.active ? (
              <>
                <Link
                  href={`/deployments/${service.active.id}`}
                  className="text-accent underline decoration-ink-subtle underline-offset-2 hover:decoration-current"
                >
                  #{shortId(service.active.id)}
                </Link>
                ,{" "}
                <TimeAgo
                  time={service.active.finished_at ?? service.active.created_at}
                />
              </>
            ) : (
              "Not deployed yet"
            )}
          </dd>
        </Facts>
      </div>
      {changed && (
        <CardFooter>
          <Link
            href={`/services/${service.id}`}
            className="text-accent underline decoration-ink-subtle underline-offset-2 hover:decoration-current"
          >
            Deploy the staged change
          </Link>{" "}
          from the Deployments tab.
        </CardFooter>
      )}
    </Card>
  );
};
