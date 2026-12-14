import { useQuery } from "@tanstack/react-query";
import { useEffect, useId, useRef, useState } from "react";
import { Icon } from "@/components/icon";
import { Link } from "@/components/link";
import { dotClass } from "@/components/ui/status";
import { queries } from "@/lib/api/queries";
import { cx } from "@/lib/cx";
import { usePathname } from "@/lib/navigation";
import { can, useRole } from "@/lib/role";
import { deploymentLook } from "@/lib/states";
import { usePopover } from "@/lib/use-popover";
import type { CrumbSwitch as Switch } from "./crumbs";

const GUTTER = 8;
const GAP = 6;

type Choice = {
  id: string;
  name: string;
  meta: React.ReactNode;
};

// The same tab of the other service.
const samePlace = (pathname: string, from: string, to: string) => {
  const prefix = `/services/${from}`;
  if (pathname === prefix || pathname.startsWith(`${prefix}/`))
    return `/services/${to}${pathname.slice(prefix.length)}`;
  return `/services/${to}`;
};

const useServiceChoices = (open: boolean, project: string) => {
  const read = useQuery({ ...queries.project(project), enabled: open });
  const choices: Choice[] | undefined = read.data?.services.map((s) => {
    if (!s.status) return { id: s.id, name: s.name, meta: "No deploys yet" };
    const look = deploymentLook(s.status);
    return {
      id: s.id,
      name: s.name,
      meta: (
        <>
          <span className={dotClass(look.tone)} aria-hidden="true" />
          {look.label}
        </>
      )
    };
  });
  return { read, choices };
};

const ChoiceList = ({
  shown,
  failed,
  selected,
  hrefFor,
  close
}: {
  shown: Choice[] | undefined;
  failed: boolean;
  selected: string;
  hrefFor: (id: string) => string;
  close: () => void;
}) =>
  shown ? (
    shown.length > 0 ? (
      <ul className="max-h-72 overflow-y-auto">
        {shown.map((c) => {
          const current = c.id === selected;
          return (
            <li key={c.id}>
              <Link
                href={hrefFor(c.id)}
                aria-current={current ? "page" : undefined}
                onClick={() => close()}
                className={cx(
                  "flex h-9 items-center gap-2 rounded-md px-2 text-ink hover:bg-raised",
                  current && "bg-raised font-medium"
                )}
              >
                <span className="min-w-0 flex-1 truncate">{c.name}</span>
                <span className="flex shrink-0 items-center gap-1.5 text-xs font-normal text-ink-muted">
                  {c.meta}
                </span>
                <Icon
                  name="check"
                  className={cx(
                    "size-3.5 shrink-0 text-accent",
                    !current && "invisible"
                  )}
                />
              </Link>
            </li>
          );
        })}
      </ul>
    ) : (
      <p className="px-2 py-2 text-ink-muted">No service is called that.</p>
    )
  ) : failed ? (
    <p className="px-2 py-2 text-ink-muted">Couldn't read the services.</p>
  ) : (
    <div className="flex justify-center py-3 text-ink-muted">
      <Icon name="spinner" className="motion-safe:animate-spin" />
    </div>
  );

// Up and down move through the filter, the choices and New; Enter follows a link as usual.
const moveFocus = (box: HTMLElement, event: KeyboardEvent) => {
  const step = { ArrowDown: 1, ArrowUp: -1 }[event.key];
  if (!step) return;
  event.preventDefault();
  const stops = [...box.querySelectorAll<HTMLElement>("input, a")];
  const at = stops.indexOf(document.activeElement as HTMLElement);
  stops[(at + step + stops.length) % stops.length]?.focus();
};

export const CrumbSwitch = ({
  of,
  anchor
}: {
  of: Switch;
  anchor: React.RefObject<HTMLElement | null>;
}) => {
  const id = useId();
  const pathname = usePathname();
  const opener = useRef<HTMLButtonElement>(null);
  const filter = useRef<HTMLInputElement>(null);
  const menu = usePopover<HTMLDivElement>("menu", opener);
  const [query, setQuery] = useState("");
  const { read, choices } = useServiceChoices(menu.open, of.project);

  const writes = can(useRole(), "member");
  const { close } = menu;
  // biome-ignore lint/correctness/useExhaustiveDependencies: a new pathname is what closes the menu
  useEffect(() => {
    close();
  }, [pathname, close]);

  const wasOpen = useRef(false);
  const { ref: box } = menu;
  useEffect(() => {
    const el = box.current;
    if (!el) return;
    const key = (event: KeyboardEvent) => moveFocus(el, event);
    el.addEventListener("keydown", key);
    return () => el.removeEventListener("keydown", key);
  }, [box]);
  useEffect(() => {
    if (menu.open) {
      wasOpen.current = true;
      filter.current?.focus();
      return;
    }
    setQuery("");
    if (!wasOpen.current) return;
    wasOpen.current = false;
    const now = document.activeElement;
    if (!now || now === document.body || box.current?.contains(now))
      opener.current?.focus({ preventScroll: true });
  }, [menu.open, box]);

  const place = () => {
    const el = menu.ref.current;
    const at = (anchor.current ?? opener.current)?.getBoundingClientRect();
    if (!el || !at) return;
    const width = el.offsetWidth || 256;
    const left = Math.min(
      Math.max(at.left, GUTTER),
      window.innerWidth - GUTTER - width
    );
    el.style.setProperty("left", `${Math.round(left)}px`);
    el.style.setProperty("top", `${Math.round(at.bottom + GAP)}px`);
  };

  const words = query.trim().toLowerCase();
  const shown = choices?.filter((c) => c.name.toLowerCase().includes(words));
  const newHref = `/projects/${of.project}/new`;

  return (
    <>
      <button
        ref={opener}
        type="button"
        aria-label="Switch service"
        data-tooltip="Switch service"
        aria-expanded={menu.open}
        aria-controls={id}
        onClick={() => {
          place();
          menu.toggle();
        }}
        className="flex h-6 w-5 cursor-pointer items-center justify-center rounded-md border-0 bg-transparent text-ink-muted hover:bg-raised hover:text-ink aria-expanded:bg-raised aria-expanded:text-ink"
      >
        <Icon name="switch" className="size-3.5" />
      </button>
      <div
        ref={menu.ref}
        id={id}
        popover="manual"
        className="fixed m-0 w-64 origin-top-left overflow-hidden rounded-lg border border-line bg-canvas p-1 text-sm text-ink shadow-lg"
      >
        <label className="mb-1 flex h-9 items-center gap-2 border-b border-line px-2 text-ink-muted">
          <Icon name="search" className="size-3.5 shrink-0" />
          <input
            ref={filter}
            type="search"
            value={query}
            onChange={(event) => setQuery(event.target.value)}
            placeholder="Find a service"
            aria-label="Find a service"
            className="h-auto min-w-0 max-w-none flex-1 rounded-none border-0 bg-transparent p-0 text-ink shadow-none outline-none placeholder:text-ink-faint focus:shadow-none focus:outline-none"
          />
        </label>
        <ChoiceList
          shown={shown}
          failed={read.isError}
          selected={of.id}
          hrefFor={(to) => samePlace(pathname, of.id, to)}
          close={close}
        />
        {writes && (
          <div className="mt-1 border-t border-line pt-1">
            <Link
              href={newHref}
              onClick={() => close()}
              className="flex h-9 items-center gap-2 rounded-md px-2 text-ink-muted hover:bg-raised hover:text-ink"
            >
              <Icon name="plus" className="size-3.5" />
              New service
            </Link>
          </div>
        )}
      </div>
    </>
  );
};
