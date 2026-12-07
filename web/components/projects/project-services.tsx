import { useQueries, useQuery } from "@tanstack/react-query";
import { useLayoutEffect, useRef, useState } from "react";
import { AutoRefresh } from "@/components/auto-refresh";
import { EmptyState } from "@/components/page";
import { Spinner, settled } from "@/components/pending";
import { ButtonLink } from "@/components/ui/button";
import { queries } from "@/lib/api/queries";
import { useProject, useProjectCrumbs } from "./frame";
import { type ServiceRow, ServicesFlow } from "./services-flow";
import { placedCells, placesOf } from "./where";

// The page's padding below the canvas, in px: main's py-5.
const BOTTOM = 20;
// The shortest the canvas gets, on a short window.
const MIN_HEIGHT = 320;

// The height that takes an element to the bottom of the window, measured
// again on each render and when the window resizes.
const useFillHeight = <T extends HTMLElement>() => {
  const ref = useRef<T>(null);
  const [height, setHeight] = useState<number>();
  useLayoutEffect(() => {
    const fit = () => {
      const el = ref.current;
      if (!el) return;
      const top = el.getBoundingClientRect().top + window.scrollY;
      setHeight(Math.max(MIN_HEIGHT, window.innerHeight - top - BOTTOM));
    };
    fit();
    window.addEventListener("resize", fit);
    return () => window.removeEventListener("resize", fit);
  });
  return [ref, height] as const;
};

// A project's Services tab: its services as a drawing of how they reach
// each other, on a canvas that fills the page and scrolls inside. Clicking
// a service opens it.
export const ProjectServices = () => {
  const project = useProject();
  useProjectCrumbs();
  const services = project.services;
  const [canvas, height] = useFillHeight<HTMLElement>();
  const board = useQuery(queries.board({ project: project.id }));
  const map = useQuery(queries.map({}));
  const links = useQuery(queries.projectLinks(project.id));
  const deploys = useQueries({
    queries: services.map((s) => queries.deployments(s.id))
  });

  if (services.length === 0) {
    return (
      <EmptyState
        title="No services yet"
        icon="apps"
        action={
          <ButtonLink href={`/projects/${project.id}/new`}>
            Add a service
          </ButtonLink>
        }
      >
        Add one from a GitHub repo, which Meridian builds, or from an image.
      </EmptyState>
    );
  }

  // The drawing shows once its placements, places, links and deploys have
  // answered, so nothing grows as its own lands.
  if (!settled([board, map, links, ...deploys])) return <Spinner />;

  const cells = board.data?.cells ?? [];
  const rows: ServiceRow[] = services.map((s, i) => ({
    service: s,
    latest: deploys[i]?.data?.deployments[0],
    cells: placedCells(cells.filter((c) => c.service_id === s.id))
  }));

  return (
    <>
      <AutoRefresh />
      <section
        ref={canvas}
        aria-label="Services"
        className="flex overflow-auto rounded-card border border-line p-4"
        style={{ height }}
      >
        <ServicesFlow
          rows={rows}
          links={links.data?.links ?? []}
          places={placesOf(map.data, board.data?.servers)}
        />
      </section>
    </>
  );
};
