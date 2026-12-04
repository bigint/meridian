import { Icon, type IconName } from "@/components/icon";
import { badgeClass } from "@/components/ui/badge";
import type { Tone } from "@/components/ui/tone";
import { cx } from "@/lib/cx";
import { parameterize } from "@/lib/text";
import { longTime, timeAgoInWords } from "@/lib/time";

const alertTone = {
  info: "border-accent/30 bg-accent-soft",
  warn: "border-warn/30 bg-warn-soft",
  bad: "border-bad/30 bg-bad-soft"
};
const alertIcon = {
  info: "text-accent-strong",
  warn: "text-warn",
  bad: "text-bad"
};

// Every page's head, the same everywhere: a tile with the page's icon (pages
// of one thing: a project, a service, a server), the title, badges beside
// it, a line of facts under it, and the actions (the children) at the far
// end.
export const PageHeader = ({
  title,
  icon,
  mono = false,
  badge,
  meta,
  children
}: {
  title: string;
  icon?: IconName;
  // For names that are identifiers, such as a container's.
  mono?: boolean;
  badge?: React.ReactNode;
  meta?: React.ReactNode;
  children?: React.ReactNode;
}) => {
  return (
    <header className="flex flex-wrap items-start gap-x-4 gap-y-3">
      <div className="flex min-w-0 flex-1 basis-80 flex-col gap-1.5">
        <div className="flex flex-wrap items-center gap-2.5">
          {icon && (
            <span
              className="grid size-9 shrink-0 place-items-center rounded-lg bg-raised text-ink-muted"
              aria-hidden="true"
            >
              <Icon name={icon} size={18} />
            </span>
          )}
          <PageTitle mono={mono}>{title}</PageTitle>
          {badge}
        </div>
        {meta && (
          <div className="flex flex-wrap items-center gap-x-3.5 gap-y-1 text-ink-muted [&_a]:text-accent [&_a:hover]:underline">
            {meta}
          </div>
        )}
      </div>
      {children && (
        <div className="flex flex-wrap items-center gap-2">{children}</div>
      )}
    </header>
  );
};

// A page's h1, as PageHeader and the pages outside the shell show it.
export const PageTitle = ({
  mono = false,
  children
}: {
  mono?: boolean;
  children: React.ReactNode;
}) => {
  return (
    <h1
      className={cx(
        "text-lg/7 font-semibold tracking-tight",
        mono && "font-mono wrap-anywhere"
      )}
    >
      {children}
    </h1>
  );
};

// A block of a page: a SectionHeader, then its content.
export const Section = ({
  className,
  ...props
}: {
  // Layout only: margin, alignment.
  className?: string;
} & React.ComponentProps<"section">) => {
  return (
    <section {...props} className={cx("flex flex-col gap-2.5", className)} />
  );
};

// A section's title line. Anything after the SectionTitle sits at the far
// end, or with align="start" just after the title.
export const SectionHeader = ({
  align = "between",
  children
}: {
  align?: "between" | "start";
  children: React.ReactNode;
}) => {
  return (
    <div
      className={cx(
        "flex flex-wrap items-center gap-2",
        align === "between" && "justify-between"
      )}
    >
      {children}
    </div>
  );
};

// A section's h2, with how many things it lists.
export const SectionTitle = ({
  id,
  count,
  children
}: {
  id: string;
  count?: number;
  children: React.ReactNode;
}) => {
  return (
    <h2 id={id} className="text-sm font-semibold">
      {children}
      {count !== undefined && (
        <span className="ms-1 font-mono font-normal text-ink-muted">
          {count}
        </span>
      )}
    </h2>
  );
};

// A titled block of a page, labelled for screen readers by its heading.
export const TitledSection = ({
  title,
  count,
  children
}: {
  title: string;
  count?: number;
  children: React.ReactNode;
}) => {
  const id = `section-${parameterize(title)}`;
  return (
    <Section aria-labelledby={id}>
      <SectionHeader>
        <SectionTitle id={id} count={count}>
          {title}
        </SectionTitle>
      </SectionHeader>
      {children}
    </Section>
  );
};

// A notice (no tone), a warning, or an error, with its icon.
export const AlertBox = ({
  tone,
  title,
  children
}: {
  tone?: "warn" | "bad";
  title?: string;
  children: React.ReactNode;
}) => {
  return (
    <div
      className={cx(
        "flex gap-2.5 rounded-md border px-3 py-2.5 text-sm",
        alertTone[tone ?? "info"]
      )}
      role={tone === "bad" ? "alert" : "status"}
    >
      <Icon
        name={tone ?? "info"}
        className={cx("mt-0.5 size-4", alertIcon[tone ?? "info"])}
      />
      <div className="flex min-w-0 flex-col gap-1">
        {title && (
          <p className="font-medium" data-testid="alert-title">
            {title}
          </p>
        )}
        {children}
      </div>
    </div>
  );
};

export const Badge = ({
  tone,
  mono,
  tooltip,
  children
}: {
  tone?: Tone;
  mono?: boolean;
  tooltip?: string;
  children: React.ReactNode;
}) => {
  return (
    <span
      className={badgeClass(tone, mono)}
      data-testid="badge"
      data-tooltip={tooltip}
    >
      {children}
    </span>
  );
};

// What a list or a section shows when it has nothing to show: a dashed box
// around the same icon, title, text and action as EmptyPage.
export const EmptyState = ({
  title,
  icon,
  action,
  children
}: {
  title: string;
  icon?: IconName;
  action?: React.ReactNode;
  children?: React.ReactNode;
}) => {
  return (
    <div className="rounded-lg border border-dashed border-line px-6 py-10">
      <Empty title={title} icon={icon} action={action}>
        {children}
      </Empty>
    </div>
  );
};

// What a whole page shows when there is nothing yet for it, such as no
// projects or no servers. It stands in for the page's header too.
export const EmptyPage = ({
  title,
  icon,
  action,
  children
}: {
  title: string;
  icon: IconName;
  action?: React.ReactNode;
  children?: React.ReactNode;
}) => {
  return (
    <div className="pt-16">
      <Empty title={title} icon={icon} action={action} heading>
        {children}
      </Empty>
    </div>
  );
};

const Empty = ({
  title,
  icon,
  action,
  heading = false,
  children
}: {
  title: string;
  icon?: IconName;
  action?: React.ReactNode;
  heading?: boolean;
  children?: React.ReactNode;
}) => {
  const Title = heading ? "h1" : "p";
  return (
    <div className="mx-auto flex max-w-md flex-col items-center gap-4 text-center">
      {icon && (
        <span className="grid size-12 place-items-center rounded-lg border border-line text-ink-muted">
          <Icon name={icon} size={22} />
        </span>
      )}
      <div className="flex flex-col gap-1">
        <Title className="text-lg font-semibold text-ink">{title}</Title>
        {children && <div className="text-ink-muted">{children}</div>}
      </div>
      {action}
    </div>
  );
};

// How long ago a time was, measured from the server's clock, with the time in
// full as a tooltip. "never" when there is no time.
export const TimeAgo = ({ time }: { time: string | null | undefined }) => {
  const date = time ? new Date(time) : null;
  if (!date || Number.isNaN(date.getTime())) {
    return <span className="text-ink-faint">never</span>;
  }
  return (
    <time
      dateTime={date.toISOString().replace(/\.\d{3}Z$/, "Z")}
      data-tooltip={longTime(date)}
    >
      {timeAgoInWords(date, new Date())} ago
    </time>
  );
};
