import { ErrorSummary } from "@/components/form-errors";
import { Icon } from "@/components/icon";
import { Alert } from "@/components/ui/alert";
import { Button, ButtonLink } from "@/components/ui/button";
import { Card, CardFooter, CardHeader } from "@/components/ui/card";
import { Field } from "@/components/ui/field";
import type { Problems } from "@/lib/api/action";

// Matches server/service/service.go's ValidName; the server stays the judge.
export const NAME_MAX = 31;
export const NAME_PATTERN = "[a-z][a-z0-9\\-]*";
export const PATH_MAX = 255;

export const fieldLabels: Record<string, string> = {
  name: "Name",
  repo: "Repository",
  branch: "Branch",
  root_dir: "Root directory",
  dockerfile_path: "Dockerfile path",
  image: "Image",
  port: "Port",
  health_path: "Health check path",
  health_timeout: "Health check timeout",
  max_retries: "Max retries",
  memory_mib: "Memory limit",
  cpu_millicores: "CPU limit",
  watch_paths: "Watch paths",
  username: "Username",
  password: "Password"
};

export const nameFor = (repo: string): string => {
  return (repo.split("/").pop() ?? "")
    .toLowerCase()
    .replace(/[^a-z0-9-]+/g, "-")
    .replace(/^[^a-z]+/, "")
    .slice(0, NAME_MAX)
    .replace(/-+$/, "");
};

export const ProblemsOf = ({ problems }: { problems: Problems }) => {
  return (
    <>
      {problems.error && (
        <Alert tone="bad">
          <p>{problems.error}</p>
        </Alert>
      )}
      <ErrorSummary errors={problems.errors} labels={fieldLabels} />
    </>
  );
};

export const Layout = ({
  heading,
  note,
  icon,
  footer,
  action,
  aside,
  children
}: {
  heading: string;
  note: React.ReactNode;
  icon: "repo" | "image";
  footer: React.ReactNode;
  action: React.ReactNode;
  aside: React.ReactNode;
  children: React.ReactNode;
}) => {
  return (
    <div className="flex flex-wrap items-start gap-6">
      <Card as="section" className="min-w-0 flex-[2_1_520px]">
        <CardHeader
          title={
            <>
              <Icon name={icon} />
              {heading}
            </>
          }
        >
          <span className="text-xs font-normal text-ink-muted">{note}</span>
        </CardHeader>
        <div className="flex flex-col gap-5 p-4">{children}</div>
        <CardFooter action={action}>
          <span>{footer}</span>
        </CardFooter>
      </Card>
      {aside}
    </div>
  );
};

// With no project it launches one; a made service is not made twice.
export const Submit = ({
  projectId,
  create
}: {
  projectId: string | undefined;
  create: { isPending: boolean; isSuccess: boolean };
}) => {
  const launching = projectId === undefined;
  return (
    <>
      {!launching && (
        <ButtonLink href={`/projects/${projectId}`} variant="plain">
          Cancel
        </ButtonLink>
      )}
      <Button
        type="submit"
        variant="primary"
        disabled={create.isPending || create.isSuccess}
      >
        <Icon name={launching ? "deploying" : "plus"} />
        {launching ? "Deploy" : "Create service"}
      </Button>
    </>
  );
};

export const NameField = ({
  errors,
  value,
  onChange,
  launching,
  placeholder
}: {
  errors?: Problems["errors"];
  value: string;
  onChange: (name: string) => void;
  launching: boolean;
  placeholder?: string;
}) => {
  return (
    <Field
      label={launching ? "Name" : "Service name"}
      hint={
        launching
          ? `Names the project and its first service. Lower case letters, digits and dashes, starting with a letter, at most ${NAME_MAX}.`
          : `Lower case letters, digits and dashes, starting with a letter, at most ${NAME_MAX}.`
      }
      name="name"
      htmlFor="service-name"
      errors={errors}
    >
      <input
        type="text"
        id="service-name"
        name="name"
        required
        maxLength={NAME_MAX}
        pattern={NAME_PATTERN}
        placeholder={placeholder}
        value={value}
        onChange={(e) => onChange(e.target.value)}
      />
    </Field>
  );
};
