import { Link } from "@/components/link";
import { TimeAgo } from "@/components/page";
import { useProject, useProjectCrumbs } from "@/components/projects/frame";
import { SettingsTab } from "@/components/settings/layout";
import { Card, CardBody, CardHeader } from "@/components/ui/card";
import { Facts } from "@/components/ui/facts";
import { shortDate } from "@/lib/time";
import { NameCard } from "./name-form";

// A project's settings · General: its name and what it is.
export const ProjectGeneralView = () => {
  const project = useProject();
  useProjectCrumbs(
    { label: "Settings", href: `/projects/${project.id}/settings` },
    { label: "General" }
  );
  return (
    <SettingsTab title="General">
      <NameCard
        id={project.id}
        name={project.name}
        services={project.services.map((s) => s.name)}
      />
      <Card
        as="section"
        id="project"
        aria-labelledby="h-project"
        className="min-w-0"
      >
        <CardHeader id="h-project" title="Project" />
        <CardBody>
          <Facts>
            <dt>ID</dt>
            <dd className="font-mono">{project.id}</dd>
            <dt>Created</dt>
            <dd>
              {shortDate(project.created_at)} (
              <TimeAgo time={project.created_at} />)
            </dd>
            <dt>Services</dt>
            <dd>
              {project.services.length === 0 ? (
                <span className="text-ink-muted">None yet</span>
              ) : (
                project.services.map((s, i) => (
                  <span key={s.id}>
                    {i > 0 && ", "}
                    <Link href={`/services/${s.id}`}>{s.name}</Link>
                  </span>
                ))
              )}
            </dd>
            <dt>Variable</dt>
            <dd>
              Every service runs with{" "}
              <code>MERIDIAN_PROJECT_NAME={project.name}</code>
            </dd>
          </Facts>
        </CardBody>
      </Card>
    </SettingsTab>
  );
};
