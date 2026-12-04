"use client";

import { useQuery } from "@tanstack/react-query";
import { useSearchParams } from "next/navigation";
import { AutoRefresh } from "@/components/auto-refresh";
import { Chip } from "@/components/board";
import { useCrumbs } from "@/components/crumbs";
import { Icon } from "@/components/icon";
import { Globe } from "@/components/map/globe";
import { MapLegend } from "@/components/map/legend";
import { Places } from "@/components/map/places";
import { Badge, PageHeader } from "@/components/page";
import { Pending } from "@/components/pending";
import { Button, ButtonLink } from "@/components/ui/button";
import { Card, CardFooter, CardHeader } from "@/components/ui/card";
import { Field, Filters } from "@/components/ui/field";
import { Disclosure } from "@/components/ui/reveal";
import { queries } from "@/lib/api/queries";
import { LABELS, pathWith } from "@/lib/drift";
import { pluralize } from "@/lib/text";

const ATTENTION = ["missing", "drifted", "stray", "stale"];
const KEYS = [
  "project",
  "app",
  "service",
  "region",
  "provider",
  "role"
] as const;
const LABEL_KEYS = ["region", "provider", "role"] as const;

// The map: where every server is, what it runs, and whether that matches.
export const MapView = () => {
  useCrumbs([{ label: "Map", href: "/map" }]);
  const search = useSearchParams();
  const query: Record<string, string | undefined> = {};
  for (const key of KEYS) query[key] = search.get(key) ?? undefined;
  const project = Number.parseInt(query.project ?? "", 10);
  const read = useQuery(
    queries.map({
      project:
        Number.isSafeInteger(project) && project > 0 ? project : undefined,
      app: query.app,
      service: query.service,
      region: query.region,
      provider: query.provider,
      role: query.role
    })
  );
  const map = read.data;
  if (!map) {
    return (
      <div data-wide="" className="flex flex-col gap-5">
        <Pending queries={[read]} />
      </div>
    );
  }
  const at = (changes: Record<string, string | undefined>) =>
    pathWith("/map", query, changes);
  const servicesFilter = map.filters.service;
  const problems = ATTENTION.map(
    (state) =>
      [state, map.sites.filter((s) => s.state === state).length] as const
  ).filter(([, n]) => n > 0);
  const deploying = map.sites.filter((s) => s.deploying).length;
  const serverCount = map.sites.reduce((n, s) => n + s.servers_count, 0);
  const silentPlaces = map.sites.filter((s) => s.stale);
  const filtered = Object.keys(map.filters).filter((k) => k !== "service");

  return (
    <div data-wide="" className="flex flex-col gap-5">
      <AutoRefresh />
      <PageHeader
        title="Map"
        meta={
          <span className="flex flex-wrap items-center gap-x-3 gap-y-1">
            {deploying > 0 && (
              <Badge tone="info">
                <Icon name="spinner" className="motion-safe:animate-spin" />
                {deploying} {deploying === 1 ? "deploy" : "deploys"} rolling out
              </Badge>
            )}
            <span>
              {pluralize(serverCount, "server")} in{" "}
              {pluralize(map.sites.length, "place")}
            </span>
            {map.hub && <span>Hub in {map.hub.name}</span>}
            {silentPlaces.length > 0 && (
              <span>{silentPlaces.map((s) => s.name).join(", ")} silent</span>
            )}
          </span>
        }
      >
        <ButtonLink href="/settings/hub">
          <Icon name="map" />
          {map.hub ? "Move hub" : "Set hub"}
        </ButtonLink>
        <ButtonLink href="/servers/add" variant="primary">
          <Icon name="plus" />
          Add server
        </ButtonLink>
      </PageHeader>

      {/* biome-ignore lint/a11y/useSemanticElements: a group of links, not form controls, so not a fieldset */}
      <div
        className="flex flex-wrap items-center gap-1.5"
        role="group"
        aria-label="Apps and places"
      >
        {map.services.length >= 2 && map.services.length <= 8 && (
          <>
            <span className="me-1 text-xs text-ink-muted">App</span>
            <Chip
              label="All"
              count={map.services.length}
              current={!servicesFilter}
              href={at({ service: undefined })}
            />
            {map.services.map(({ service, count }) => (
              <Chip
                key={service}
                label={service}
                count={count}
                current={servicesFilter === service}
                href={at({
                  service: servicesFilter === service ? undefined : service
                })}
              />
            ))}
            <span className="mx-1.5 h-5 w-px bg-line" aria-hidden="true"></span>
          </>
        )}
        {(problems.length > 0 || deploying > 0) && (
          <span className="me-1 text-xs text-ink-muted">Places</span>
        )}
        {problems.map(([state, n]) => (
          <Chip
            key={state}
            label={LABELS[state] ?? state}
            count={n}
            state={state}
          />
        ))}
        {deploying > 0 && (
          <Chip label="Deploying" count={deploying} state="deploying" />
        )}
        {problems.length === 0 && deploying === 0 && map.sites.length > 0 && (
          <Chip label="Every place matches its deployment" state="in_sync" />
        )}
      </div>

      <Disclosure summary="Filters" open={filtered.length > 0}>
        <Filters key={search.toString()} action="/map">
          {servicesFilter && (
            <input type="hidden" name="service" value={servicesFilter} />
          )}
          <Field label="App" name="app">
            <input
              type="search"
              id="app"
              name="app"
              defaultValue={query.app}
              placeholder="Service"
            />
          </Field>
          <Field label="Project" name="project">
            <select
              id="project"
              name="project"
              defaultValue={query.project ?? ""}
            >
              <option value="">All</option>
              {map.projects.map((p) => (
                <option key={p.id} value={p.id}>
                  {p.name}
                </option>
              ))}
            </select>
          </Field>
          {LABEL_KEYS.map((key) => (
            <Field
              key={key}
              label={key.charAt(0).toUpperCase() + key.slice(1)}
              htmlFor={key}
              name={key}
            >
              <select id={key} name={key} defaultValue={query[key] ?? ""}>
                <option value="">All</option>
                {(map.label_values[key] ?? []).map((v) => (
                  <option key={v} value={v}>
                    {v}
                  </option>
                ))}
              </select>
            </Field>
          ))}
          <Button type="submit">Apply</Button>
          {Object.keys(map.filters).length > 0 && (
            <ButtonLink href="/map" variant="plain">
              Clear
            </ButtonLink>
          )}
        </Filters>
      </Disclosure>

      <Card className="flex min-w-0 flex-col">
        <CardHeader>
          <span>Fleet</span>
          <span className="text-xs font-normal text-ink-muted">
            Drag to turn
          </span>
        </CardHeader>
        <div className="flex-1 overflow-hidden bg-surface px-3 py-8 sm:px-4">
          <Globe map={map} />
        </div>
        <div className="border-t border-line px-4 py-2.5">
          <MapLegend hub={Boolean(map.hub)} />
        </div>
        <CardFooter>
          Positions come from each server&apos;s place.{" "}
          {map.unlocated.length > 0 ? (
            <>
              {pluralize(map.unlocated.length, "server")} without a location (
              {map.unlocated.slice(0, 5).join(", ")}
              {map.unlocated.length > 5 && "…"}). Add <code>lat=…,lng=…</code>{" "}
              to <code>MERIDIAN_LABELS</code> on their agent, or set it on the
              server page.
            </>
          ) : (
            "Every server has one."
          )}
        </CardFooter>
      </Card>

      <Places map={map} />
    </div>
  );
};
