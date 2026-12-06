import { ErrorSummary } from "@/components/form-errors";
import { Icon } from "@/components/icon";
import { CardFoot } from "@/components/settings/layout";
import { Alert } from "@/components/ui/alert";
import { Button, ButtonLink } from "@/components/ui/button";
import { CardHeader } from "@/components/ui/card";
import { Field } from "@/components/ui/field";
import type { Problems } from "@/lib/api/action";

// The server's rules for a service's (or a project's) name: lower case
// letters, digits and dashes, starting with a letter, at most 31
// (server/src/service/mod.rs valid_name). The server stays the judge.
export const NAME_MAX = 31;
export const NAME_PATTERN = "[a-z][a-z0-9\\-]*";
// The longest Dockerfile path or branch name the server keeps.
export const PATH_MAX = 255;

// How each field's name starts a sentence: "Port is not a number".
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
  volume_path: "Volume",
  memory_mib: "Memory limit",
  cpu_millicores: "CPU limit",
  watch_paths: "Watch paths",
  username: "Username",
  password: "Password"
};

// nameFor turns a repository's name into a service name: lower case
// letters, digits and dashes, starting with a letter, at most 31.
export const nameFor = (repo: string): string => {
  return (repo.split("/").pop() ?? "")
    .toLowerCase()
    .replace(/[^a-z0-9-]+/g, "-")
    .replace(/^[^a-z]+/, "")
    .slice(0, NAME_MAX)
    .replace(/-+$/, "");
};

// What the API said is wrong: the one line, then each field's.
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

// The form's card, and the aside beside it. footer is the sentence at its
// foot, action the buttons at the far end.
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
  note?: React.ReactNode;
  icon: "repo" | "image";
  footer: React.ReactNode;
  action: React.ReactNode;
  aside: React.ReactNode;
  children: React.ReactNode;
}) => {
  return (
    <div className="flex flex-wrap items-start gap-6">
      <section className="min-w-0 flex-[2_1_520px] rounded-card border border-line bg-canvas">
        <CardHeader
          title={
            <>
              <Icon name={icon} />
              {heading}
            </>
          }
        >
          {note && (
            <span className="text-xs font-normal text-ink-muted">{note}</span>
          )}
        </CardHeader>
        <div className="flex flex-col gap-5 p-4">{children}</div>
        <CardFoot action={action}>
          <span>{footer}</span>
        </CardFoot>
      </section>
      {aside}
    </div>
  );
};

// The form's buttons: Cancel back to the project, then the one that makes
// it ("Deploy" when it starts a new project too).
export const Submit = ({
  pending,
  launching,
  cancel
}: {
  pending: boolean;
  launching: boolean;
  cancel?: string;
}) => {
  return (
    <>
      {cancel && (
        <ButtonLink href={cancel} variant="plain">
          Cancel
        </ButtonLink>
      )}
      <Button type="submit" variant="primary" disabled={pending}>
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
