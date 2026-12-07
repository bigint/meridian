import { Icon } from "@/components/icon";
import { Link } from "@/components/link";
import { Section, SectionHeader, SectionTitle } from "@/components/page";
import type { components } from "@/lib/api/schema";
import { cx } from "@/lib/cx";

type Step = {
  title: string;
  detail: string;
  href: string;
  done: boolean | undefined;
};

export const gettingStartedSteps = ({
  github,
  cloudflare,
  started
}: {
  github: boolean | undefined;
  cloudflare: boolean | undefined;
  started: components["schemas"]["GettingStarted"];
}): Step[] => [
  {
    title: "Connect GitHub",
    detail: "Add a token so Meridian can build your repos.",
    href: "/settings/github",
    done: github
  },
  {
    title: "Connect Cloudflare",
    detail: "Add a token so your services can be served on your domains.",
    href: "/settings/cloudflare",
    done: cloudflare
  },
  {
    title: "Add a server",
    detail: "Run the join command on a server. Your services run on it.",
    href: "/servers/add",
    done: started.reports
  },
  {
    title: "Create a project",
    detail: "From a GitHub repo, a Docker image, or empty.",
    href: "/projects/new",
    done: started.projects
  },
  {
    title: "Deploy something",
    detail:
      "Meridian builds the repo and runs it; add a domain to put it live.",
    href: "/projects/new",
    done: started.deploys
  }
];

export const GettingStarted = ({ steps }: { steps: Step[] }) => {
  return (
    <Section aria-labelledby="section-getting-started">
      <SectionHeader>
        <SectionTitle id="section-getting-started">
          Getting started
        </SectionTitle>
      </SectionHeader>
      <ol className="grid grid-cols-auto-sm gap-2">
        {steps.map((step, i) => (
          <li
            key={step.title}
            className={cx(
              "flex gap-3 rounded-card border p-3",
              step.done ? "border-line bg-surface" : "border-accent/40"
            )}
          >
            <span
              className={cx(
                "grid size-6 shrink-0 place-items-center rounded-full text-xs font-semibold",
                step.done ? "bg-ok-soft text-ok" : "bg-accent text-accent-ink"
              )}
            >
              {step.done ? <Icon name="check" className="size-3.5" /> : i + 1}
            </span>
            <div>
              {step.done ? (
                <span className="font-medium text-ink-muted line-through">
                  <span className="sr-only">Done: </span>
                  {step.title}
                </span>
              ) : (
                <Link href={step.href} className="font-medium text-ink">
                  {step.title}
                </Link>
              )}
              <p className="mt-0.5 text-xs text-ink-muted">{step.detail}</p>
            </div>
          </li>
        ))}
      </ol>
    </Section>
  );
};
