import { useQuery } from "@tanstack/react-query";
import { useEffect, useRef, useState } from "react";
import { AutoRefresh } from "@/components/auto-refresh";
import { formatValue } from "@/components/charts/format";
import { Meter } from "@/components/charts/meter";
import { Link } from "@/components/link";
import { fleetNow } from "@/components/overview/figures";
import { useFleetHourRead } from "@/components/overview/fleet-now";
import { queries } from "@/lib/api/queries";
import { cx } from "@/lib/cx";
import { usePathname } from "@/lib/navigation";
import { formatNumber, pluralize } from "@/lib/text";
import { usePopover } from "@/lib/use-popover";
import { Icon } from "./icon";
import { type Count, isCurrent, PLACES, type Place } from "./places";

// The shell exception in app.css switches the tooltips on.
const item =
  "items-center gap-3 rounded-lg px-2.5 py-2 text-sm text-ink-muted icons:size-4.5 hover:bg-raised hover:text-ink lg:collapsed:size-10 lg:collapsed:justify-center lg:collapsed:p-0";
const label = "min-w-0 flex-1 truncate lg:collapsed:sr-only";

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
    select: (data) =>
      data.deployments.filter(
        (d) =>
          d.status === "queued" ||
          d.status === "building" ||
          d.status === "deploying"
      ).length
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
      data-tooltip={place.label}
      aria-current={isCurrent(place.href, pathname) ? "page" : undefined}
    >
      <Icon name={place.icon} />
      <span className={label}>{place.label}</span>
      {count && (
        <span
          className={cx(
            "text-xs tabular-nums lg:collapsed:sr-only",
            count.warn ? "text-warn" : "text-ink-muted"
          )}
        >
          {count.text}
        </span>
      )}
    </Link>
  );
};

const usedOf = (used: number, total: number): string => {
  const a = formatValue(used, "bytes");
  const b = formatValue(total, "bytes");
  const unit = b.split(" ")[1];
  return a.endsWith(` ${unit}`) ? `${a.split(" ")[0]} / ${b}` : `${a} / ${b}`;
};

const FootMeter = ({
  label,
  value,
  share
}: {
  label: string;
  value: string;
  share: number;
}) => {
  return (
    <div className="flex flex-col gap-1.5">
      <div className="flex justify-between text-xs text-ink-muted">
        <span>{label}</span>
        <span>{value}</span>
      </div>
      <Meter value={share} max={1} className="w-full" />
    </div>
  );
};

const FleetFoot = () => {
  const { data } = useQuery(queries.servers());
  const hour = useFleetHourRead();
  const now = fleetNow(hour.data);
  if (!data) return null;
  const total = data.servers.length;
  const reporting = data.servers.filter(
    (server) => server.reporting && !server.stale
  ).length;
  const healthy = total > 0 && reporting === total;
  const title =
    total === 0
      ? "No servers yet"
      : healthy
        ? "Fleet healthy"
        : reporting === 0
          ? "No server reporting"
          : "Fleet degraded";
  const detail = `${formatNumber(reporting)} of ${pluralize(total, "server")} reporting`;
  return (
    <div
      className="flex flex-col gap-2.5 border-t border-line px-2.5 pt-3 lg:collapsed:items-center lg:collapsed:px-0"
      data-tooltip={total > 0 ? `${title}: ${detail}` : title}
    >
      <div className="flex items-center gap-2 text-sm font-medium">
        <span
          className={cx(
            "size-2 shrink-0 rounded-full",
            healthy ? "bg-ok" : total === 0 ? "bg-ink-subtle" : "bg-warn"
          )}
          aria-hidden="true"
        />
        <span className="lg:collapsed:sr-only">{title}</span>
      </div>
      {total > 0 && (
        <p className="text-xs text-ink-muted lg:collapsed:sr-only">{detail}</p>
      )}
      {/* Keep the meters' room while the hour loads so the footer doesn't grow. */}
      {hour.isPending && reporting > 0 && (
        <div className="invisible flex flex-col gap-1.5 lg:collapsed:hidden">
          <FootMeter label="CPU" value="" share={0} />
          <FootMeter label="Memory" value="" share={0} />
        </div>
      )}
      {now && (now.cpu != null || now.memory) && (
        <div className="flex flex-col gap-1.5 lg:collapsed:hidden">
          {now.cpu != null && (
            <FootMeter
              label="CPU"
              value={formatValue(now.cpu, "percent")}
              share={now.cpu / 100}
            />
          )}
          {now.memory && (
            <FootMeter
              label="Memory"
              value={usedOf(now.memory.used, now.memory.total)}
              share={now.memory.used / now.memory.total}
            />
          )}
        </div>
      )}
    </div>
  );
};

const saveCollapsed = (from: HTMLElement | null, collapsed: boolean) => {
  from?.closest("[data-shell]")?.toggleAttribute("data-collapsed", collapsed);
  // biome-ignore lint/suspicious/noDocumentCookie: the Cookie Store API isn't in every browser Meridian supports
  document.cookie = `sidebar=${collapsed ? "collapsed" : "expanded"}; path=/; max-age=31536000; SameSite=Lax`;
};

// The width is a cookie read before the first render, so a reload doesn't flicker.
export const Sidebar = ({ collapsed: initial }: { collapsed: boolean }) => {
  const pathname = usePathname();
  const counts = useCounts();
  const { data: session } = useQuery(queries.session());
  const [collapsed, setCollapsed] = useState(initial);
  const toggle = useRef<HTMLButtonElement>(null);
  const drawer = usePopover<HTMLElement>("drawer");

  // The sidebar outlives navigation, so the phone drawer has to be closed
  // by hand once a place has been picked.
  // biome-ignore lint/correctness/useExhaustiveDependencies: a new pathname is what closes the drawer
  useEffect(() => {
    drawer.close();
  }, [pathname]);

  const flip = () => {
    const next = !collapsed;
    saveCollapsed(toggle.current, next);
    setCollapsed(next);
  };

  const toggleLabel = collapsed ? "Expand sidebar" : "Collapse sidebar";

  return (
    <aside
      ref={drawer.ref}
      id="sidebar"
      className="fixed inset-y-0 start-0 z-40 h-svh w-64 overflow-y-auto border-e border-line bg-surface lg:sticky lg:top-0 lg:z-auto lg:block lg:w-auto lg:max-w-none"
      popover="manual"
      aria-label="Navigation"
    >
      <AutoRefresh topics={["projects", "fleet"]} keys={COUNTED} />
      <div className="flex h-full flex-col gap-1 p-3 lg:collapsed:items-center">
        <Link
          href="/"
          className="mb-3 flex items-center gap-2.25 px-1.75 text-sm font-semibold lg:collapsed:px-0"
          data-tooltip="Meridian"
        >
          <Icon name="logo" className="text-accent" size={24} />
          <span className="lg:collapsed:sr-only">Meridian</span>
          {session && (
            <span className="ms-auto rounded border border-line px-1.5 font-mono text-xs font-normal text-ink-muted lg:collapsed:sr-only">
              {/^\d/.test(session.version)
                ? `v${session.version}`
                : session.version}
            </span>
          )}
        </Link>

        <nav className="flex flex-col gap-1" aria-label="Main">
          {PLACES.map((place) => (
            <PlaceLink
              key={place.href}
              place={place}
              pathname={pathname}
              count={place.count && counts[place.count]}
            />
          ))}
        </nav>

        <div className="mt-auto flex flex-col gap-3 pt-3">
          <FleetFoot />
          <button
            ref={toggle}
            type="button"
            className={cx(
              item,
              "hidden cursor-pointer border-0 bg-transparent text-start lg:flex"
            )}
            onClick={flip}
            aria-label={toggleLabel}
            aria-expanded={!collapsed}
            data-tooltip={toggleLabel}
          >
            <Icon name="collapse" className="lg:collapsed:hidden" />
            <Icon name="expand" className="hidden lg:collapsed:block" />
            <span className={label}>{toggleLabel}</span>
          </button>
        </div>
      </div>
    </aside>
  );
};
