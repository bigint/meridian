import { Icon, type IconName } from "@/components/icon";
import { Link } from "@/components/link";
import { usePathname } from "@/lib/navigation";

// A section of a settings area: its path under the area's base, its name
// and its icon.
export type SettingsSection = [string, string, IconName];

// The Settings sections, in order, each a page of its own under /settings.
// /settings opens the first.
// The icons are the ones the sidebar and the cards use for the same things.
const sections: SettingsSection[] = [
  ["account", "Account", "user"],
  ["hub", "Location", "pin"],
  ["github", "GitHub", "git_host"],
  ["cloudflare", "Cloudflare", "traffic"],
  ["database", "Database", "database"],
  ["about", "About", "info"]
];

// The main sidebar's link look: size, gap, colours and the current one.
const linkLook =
  "flex items-center gap-3 rounded-lg px-2.5 py-2 text-sm text-ink-muted icons:size-4.5 hover:bg-raised hover:text-ink aria-[current=page]:bg-accent-soft aria-[current=page]:font-medium aria-[current=page]:text-accent";

// SettingsNav links the sections down the left, the one on screen marked
// as the page. On a narrow screen it sits above the content.
const SettingsNav = ({
  base,
  sections,
  label
}: {
  base: string;
  sections: SettingsSection[];
  label: string;
}) => {
  const pathname = usePathname();
  return (
    <nav
      aria-label={label}
      className="top-17 max-w-50 flex-[1_1_160px] lg:sticky"
    >
      <div className="flex flex-col gap-1">
        {sections.map(([id, label, icon]) => {
          const href = `${base}/${id}`;
          const here = pathname === href || pathname.startsWith(`${href}/`);
          return (
            <Link
              key={id}
              href={href}
              aria-current={here ? "page" : undefined}
              className={linkLook}
            >
              <Icon name={icon} />
              {label}
            </Link>
          );
        })}
      </div>
    </nav>
  );
};

// SettingsFrame is what every settings page shares: the section nav on the
// left, and the page's content beside it. The breadcrumbs name the page, so
// there is no visible title. Without sections it is Meridian's own Settings;
// a server's, a project's or a service's settings pass theirs.
export const SettingsFrame = ({
  base = "/settings",
  sections: own = sections,
  label = "Settings sections",
  children
}: {
  base?: string;
  sections?: SettingsSection[];
  label?: string;
  children: React.ReactNode;
}) => {
  return (
    <div className="flex flex-wrap items-start gap-8">
      <SettingsNav base={base} sections={own} label={label} />
      <div className="flex min-w-0 flex-[999_1_560px] flex-col gap-4">
        {children}
      </div>
    </div>
  );
};

// SettingsTab is one section's content: its name as the page's heading,
// for screen readers only (the breadcrumbs show it), then its cards.
export const SettingsTab = ({
  title,
  children
}: {
  title: string;
  children: React.ReactNode;
}) => {
  return (
    <>
      <h1 className="sr-only">{title}</h1>
      {children}
    </>
  );
};
