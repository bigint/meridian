import { useQuery } from "@tanstack/react-query";
import { useEffect } from "react";
import { AccountMenu } from "@/components/account-menu";
import { AutoRefresh } from "@/components/auto-refresh";
import { Link } from "@/components/link";
import { queries } from "@/lib/api/queries";
import { cx } from "@/lib/cx";
import { usePathname } from "@/lib/navigation";
import { useCan } from "@/lib/role";
import { isBusy } from "@/lib/states";
import { formatNumber } from "@/lib/text";
import { usePopover } from "@/lib/use-popover";
import { Icon } from "./icon";
import { type Count, isCurrent, PLACES, type Place } from "./places";

const item =
  "items-center gap-3 rounded-lg px-2.5 py-2 text-sm text-ink-muted icons:size-4.5 hover:bg-raised hover:text-ink";
const label = "min-w-0 flex-1 truncate";

// The shell outlives pages, so the counts refresh on their own topics.
const RECENT = { limit: 100 };
const COUNTED = [["projects"], ["servers"], ["deployments", RECENT]];

// Each keeps only its number so a refetch with the same count doesn't redraw.
const useCounts = (): Partial<
  Record<Count, { text: string; warn?: boolean }>
> => {
  const projects = useQuery({
    ...queries.projects(),
    select: (data) => data.projects.length
  });
  const servers = useQuery({
    ...queries.servers(),
    select: (data) => data.servers.length
  });
  const silent = useQuery({
    ...queries.servers(),
    select: (data) => data.servers.filter((s) => s.reporting && s.stale).length
  }).data;
  const running = useQuery({
    ...queries.recentDeployments(RECENT),
    select: (data) => data.deployments.filter((d) => isBusy(d.status)).length
  }).data;
  const failed = useQuery({
    ...queries.recentDeployments(RECENT),
    select: (data) => {
      const seen = new Set<string>();
      let n = 0;
      for (const d of data.deployments) {
        if (seen.has(d.service.id)) continue;
        seen.add(d.service.id);
        if (d.status === "failed") n++;
      }
      return n;
    }
  }).data;
  return {
    projects:
      projects.data === undefined
        ? undefined
        : { text: formatNumber(projects.data) },
    deployments: failed
      ? { text: `${formatNumber(failed)} failed`, warn: true }
      : running
        ? { text: `${formatNumber(running)} running` }
        : undefined,
    servers: silent
      ? { text: `${formatNumber(silent)} silent`, warn: true }
      : servers.data === undefined
        ? undefined
        : { text: formatNumber(servers.data) }
  };
};

const PlaceLink = ({
  place,
  pathname,
  count
}: {
  place: Place;
  pathname: string;
  count?: { text: string; warn?: boolean };
}) => {
  return (
    <Link
      href={place.href}
      className={cx(
        item,
        "relative flex aria-[current=page]:bg-accent-soft aria-[current=page]:font-medium aria-[current=page]:text-accent"
      )}
      aria-current={isCurrent(place.href, pathname) ? "page" : undefined}
    >
      <Icon name={place.icon} />
      <span className={label}>{place.label}</span>
      {count && (
        <span
          className={cx(
            "text-xs tabular-nums",
            count.warn ? "text-warn" : "text-ink-muted"
          )}
        >
          {count.text}
        </span>
      )}
    </Link>
  );
};

export const Sidebar = () => {
  const pathname = usePathname();
  const counts = useCounts();
  const { data: session } = useQuery(queries.session());
  const admin = useCan("admin");
  const drawer = usePopover<HTMLElement>("drawer");

  // The sidebar outlives navigation, so the phone drawer has to be closed
  // by hand once a place has been picked.
  // biome-ignore lint/correctness/useExhaustiveDependencies: a new pathname is what closes the drawer
  useEffect(() => {
    drawer.close();
  }, [pathname]);

  return (
    <aside
      ref={drawer.ref}
      id="sidebar"
      className="fixed inset-y-0 start-0 z-40 h-svh w-64 overflow-y-auto border-e border-line bg-surface lg:sticky lg:top-0 lg:z-auto lg:block lg:w-auto lg:max-w-none"
      popover="manual"
      aria-label="Navigation"
    >
      <AutoRefresh topics={["projects", "fleet"]} keys={COUNTED} />
      <div className="flex h-full flex-col gap-1 p-3">
        <Link
          href="/"
          className="mb-3 flex items-center gap-2.25 px-1.75 text-sm font-semibold"
        >
          <Icon name="logo" className="text-accent" size={24} />
          <span>Meridian</span>
          {session && (
            <span className="ms-auto rounded border border-line px-1.5 font-mono text-xs font-normal text-ink-muted">
              {/^\d/.test(session.version)
                ? `v${session.version}`
                : session.version}
            </span>
          )}
        </Link>

        <nav className="flex flex-col gap-1" aria-label="Main">
          {PLACES.filter((place) => admin || !place.admin).map((place) => (
            <PlaceLink
              key={place.href}
              place={place}
              pathname={pathname}
              count={place.count && counts[place.count]}
            />
          ))}
        </nav>

        <div className="mt-auto border-t border-line pt-3">
          <AccountMenu />
        </div>
      </div>
    </aside>
  );
};
