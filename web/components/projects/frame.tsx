import { useQuery } from "@tanstack/react-query";
import { createContext, use, useEffect, useState } from "react";
import { createPortal } from "react-dom";
import { ConfirmButton } from "@/components/confirm-button";
import { useCrumbs } from "@/components/crumbs";
import { Icon } from "@/components/icon";
import { Link } from "@/components/link";
import { Pending } from "@/components/pending";
import { type PathTab, PathTabs } from "@/components/ui/path-tabs";
import { useAction } from "@/lib/api/action";
import { queries } from "@/lib/api/queries";
import type { ProjectDetail } from "@/lib/api/types";
import { cx } from "@/lib/cx";
import { isCanvasPath, useIdParam, usePathname } from "@/lib/navigation";
import { can, useRole } from "@/lib/role";
import { isBusy } from "@/lib/states";
import { pluralize, toSentence } from "@/lib/text";
import { titleOf, useDocumentTitle } from "@/lib/use-document-title";
import { applyChanges } from "@/views/shell/services/changes";
import { AddMenu } from "./add-menu";

type Project = ProjectDetail;

const ProjectContext = createContext<Project | null>(null);

export const useProject = (): Project => {
  const project = use(ProjectContext);
  if (!project) throw new Error("useProject is only for pages in ProjectFrame");
  return project;
};

// The tab names go in the title; the top bar's tabs show them already.
export const useProjectCrumbs = (label?: string) => {
  const project = useProject();
  useDocumentTitle(titleOf(label, project.name, "Project"));
  useCrumbs([
    { label: "Projects", href: "/projects" },
    {
      label: project.name,
      href: `/projects/${project.id}`
    }
  ]);
};

// An element the top bar keeps for a page's own parts, once it's there.
const useSlot = (id: string): HTMLElement | null => {
  const [el, setEl] = useState<HTMLElement | null>(null);
  useEffect(() => setEl(document.getElementById(id)), [id]);
  return el;
};

const TopTabs = ({ base, tabs }: { base: string; tabs: PathTab[] }) => {
  const pathname = usePathname();
  const here = pathname === base ? "" : pathname.slice(base.length + 1);
  return (
    <nav aria-label="Project" className="flex items-stretch gap-0.5">
      {tabs.map(({ path, label }) => {
        const current = path
          ? here === path || here.startsWith(`${path}/`)
          : here === "";
        return (
          <Link
            key={path}
            href={path ? `${base}/${path}` : base}
            aria-current={current ? "page" : undefined}
            className="flex items-center border-b-2 border-transparent px-2.5 text-sm text-ink-muted no-underline hover:text-ink aria-[current=page]:border-ink aria-[current=page]:font-medium aria-[current=page]:text-ink"
          >
            {label}
          </Link>
        );
      })}
    </nav>
  );
};

// Every service's staged changes, deployed together.
const DeployStaged = ({ project }: { project: Project }) => {
  const staged = project.services.filter(
    (s) => s.staged > 0 && !isBusy(s.status)
  );
  const changes = staged.reduce((n, s) => n + s.staged, 0);
  const deploy = useAction({
    run: () => Promise.all(staged.map((s) => applyChanges(s.id))),
    done: () => ({
      notice: `Deploying ${pluralize(staged.length, "service")}.`
    }),
    alert: true
  });
  if (staged.length === 0) return null;
  return (
    <>
      <span className="inline-flex h-7 items-center gap-1.5 rounded-md border border-line-strong bg-raised px-2.5 text-xs text-ink-muted max-xl:hidden">
        <Icon name="pencil" size={14} />
        {pluralize(changes, "change")} staged
      </span>
      <ConfirmButton
        message={`Deploy ${pluralize(staged.length, "service")}?`}
        detail={
          staged.length === 1
            ? `${staged[0]?.name} deploys with its staged changes.`
            : `${toSentence(staged.map((s) => s.name))} each deploy with their staged changes.`
        }
        confirmLabel="Deploy"
        cancelLabel="Not now"
        size="small"
        disabled={deploy.isPending}
        onConfirm={() => deploy.mutate()}
      >
        <Icon name="deploying" />
        Deploy
      </ConfirmButton>
    </>
  );
};

export const ProjectFrame = ({ children }: { children: React.ReactNode }) => {
  const id = useIdParam();
  const canvas = isCanvasPath(usePathname());
  const writes = can(useRole(), "member");
  const tabSlot = useSlot("topbar-tabs");
  const actionSlot = useSlot("topbar-actions");
  const read = useQuery(queries.project(id));
  const project = read.data;
  if (!project) {
    return (
      <div data-wide="">
        <Pending queries={[read]} />
      </div>
    );
  }

  const base = `/projects/${project.id}`;
  const tabs: PathTab[] = [
    { path: "", label: "Services", count: project.services.length },
    { path: "metrics", label: "Metrics" },
    { path: "observability", label: "Observability" },
    { path: "settings", label: "Settings" }
  ];
  // The tabs and actions sit in the top bar; the canvas has its own Add.
  return (
    <div
      data-wide=""
      data-bleed={canvas ? "" : undefined}
      className={cx("flex flex-col", !canvas && "gap-5")}
    >
      {tabSlot && createPortal(<TopTabs base={base} tabs={tabs} />, tabSlot)}
      {actionSlot &&
        createPortal(
          <>
            {writes && <DeployStaged project={project} />}
            {writes && !canvas && <AddMenu projectId={project.id} />}
          </>,
          actionSlot
        )}
      {/* The top bar has no room for the tabs on a phone. */}
      <div className={cx("md:hidden", canvas && "px-4 pt-3")}>
        <PathTabs label="Project" base={base} tabs={tabs} />
      </div>
      <ProjectContext value={project}>{children}</ProjectContext>
    </div>
  );
};
