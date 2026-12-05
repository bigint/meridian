"use client";

import { useQuery } from "@tanstack/react-query";
import { useSearchParams } from "next/navigation";
import { AutoRefresh } from "@/components/auto-refresh";
import {
  SelectFilter,
  TextFilter,
  useFilter
} from "@/components/board/filters";
import { useCrumbs } from "@/components/crumbs";
import { Icon } from "@/components/icon";
import { MapLegend } from "@/components/map/legend";
import { Places } from "@/components/map/places";
import { World } from "@/components/map/world";
import { Badge, PageHeader } from "@/components/page";
import { Pending } from "@/components/pending";
import { ButtonLink } from "@/components/ui/button";
import { Card, CardFooter, CardHeader } from "@/components/ui/card";
import { Chip } from "@/components/ui/chip";
import { Filters } from "@/components/ui/field";
import { Disclosure } from "@/components/ui/reveal";
import { queries } from "@/lib/api/queries";
import { LABELS } from "@/lib/drift";
import { ATTENTION, driftLook } from "@/lib/states";
import { pluralize, sentenceCase } from "@/lib/text";
import { asId } from "@/lib/uuid";

const KEYS = ["project", "q", "service", "region", "provider", "role"] as const;
const LABEL_KEYS = ["region", "provider", "role"] as const;

// The map: where every server is, what it runs, and whether that matches.
export const MapView = () => {
  useCrumbs([{ label: "Map", href: "/map" }]);
  const search = useSearchParams();
  const query: Record<string, string | undefined> = {};
  for (const key of KEYS) query[key] = search.get(key) ?? undefined;
  const project = asId(query.project);
  const filter = useFilter(query);
  const read = useQuery(
    queries.map({
      project,
      q: query.q,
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
  const servicesFilter = map.filters.service;
  const problems = [...ATTENTION]
    .map(
      (state) =>
        [state, map.sites.filter((s) => s.state === state).length] as const
    )
    .filter(([, n]) => n > 0);
  const deploying = map.sites.filter((s) => s.deploying).length;
  const serverCount = map.sites.reduce((n, s) => n + s.servers_count, 0);
  const silentPlaces = map.sites.filter((s) => s.stale);
  const filtered = Object.keys(map.filters).filter(
    (k) => k !== "service" && k !== "project"
  );

  return (
    <div data-wide="" className="flex flex-col gap-5">
      <AutoRefresh />
      <PageHeader
        title="Map"
        badge={
          deploying > 0 && (
            <Badge tone="info">
              <Icon name="spinner" className="motion-safe:animate-spin" />
              {pluralize(deploying, "deploy")} rolling out
            </Badge>
          )
        }
        meta={
          <>
            <span>
              {pluralize(serverCount, "server")} in{" "}
              {pluralize(map.sites.length, "place")}
            </span>
            {map.hub && <span>Hub in {map.hub.name}</span>}
            {silentPlaces.length > 0 && (
              <span>{silentPlaces.map((s) => s.name).join(", ")} silent</span>
            )}
          </>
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

      {/* biome-ignore lint/a11y/useSemanticElements: pickers and state chips side by side, not one form, so not a fieldset */}
      <div
        className="flex flex-wrap items-center gap-1.5"
        role="group"
        aria-label="Projects, services and places"
      >
        {map.projects.length >= 2 && (
          <label className="flex items-center gap-2 text-xs font-medium text-ink-muted">
            Project
            <select
              value={query.project ?? ""}
              onChange={(e) =>
                filter({
                  project: e.target.value || undefined,
                  service: undefined
                })
              }
            >
              <option value="">All projects</option>
              {map.projects.map((p) => (
                <option key={p.id} value={String(p.id)}>
                  {p.name}
                </option>
              ))}
            </select>
          </label>
        )}
        {(map.service_names.length >= 2 || servicesFilter) && (
          <label className="flex items-center gap-2 text-xs font-medium text-ink-muted">
            Service
            <select
              value={servicesFilter ?? ""}
              onChange={(e) => filter({ service: e.target.value || undefined })}
            >
              <option value="">
                All services ({map.service_names.length})
              </option>
              {servicesFilter &&
                !map.service_names.some(
                  (n) => n.service === servicesFilter
                ) && <option value={servicesFilter}>{servicesFilter}</option>}
              {map.service_names.map(({ service, count }) => (
                <option key={service} value={service}>
                  {count > 1 ? `${service} (${count})` : service}
                </option>
              ))}
            </select>
          </label>
        )}
        {(map.projects.length >= 2 || map.service_names.length >= 2) && (
          <span className="mx-1.5 h-5 w-px bg-line" aria-hidden="true"></span>
        )}
        {(problems.length > 0 || deploying > 0) && (
          <span className="me-1 text-xs text-ink-muted">Places</span>
        )}
        {problems.map(([state, n]) => (
          <Chip key={state} tone={driftLook(state).tone} count={n}>
            {LABELS[state] ?? state}
          </Chip>
        ))}
        {deploying > 0 && (
          <Chip tone={driftLook("deploying").tone} count={deploying}>
            Deploying
          </Chip>
        )}
        {problems.length === 0 && deploying === 0 && map.sites.length > 0 && (
          <Chip tone={driftLook("in_sync").tone}>
            Every place matches its deployment
          </Chip>
        )}
      </div>

      <Disclosure summary="Filters" open={filtered.length > 0}>
        <Filters onSubmit={(e) => e.preventDefault()}>
          <TextFilter
            id="q"
            label="Service"
            value={query.q ?? ""}
            placeholder="Name"
            onChange={(q) => filter({ q })}
          />
          {LABEL_KEYS.map((key) => (
            <SelectFilter
              key={key}
              id={key}
              label={sentenceCase(key)}
              value={query[key] ?? ""}
              options={(map.label_values[key] ?? []).map((v) => ({
                value: v,
                label: v
              }))}
              onChange={(value) => filter({ [key]: value })}
            />
          ))}
          {Object.keys(map.filters).length > 0 && (
            <ButtonLink href="/map" variant="plain">
              Clear
            </ButtonLink>
          )}
        </Filters>
      </Disclosure>

      <Card className="flex min-w-0 flex-col">
        <CardHeader title="Fleet" />
        <div className="flex-1 overflow-hidden bg-surface px-3 py-6 sm:px-4">
          <World map={map} />
        </div>
        <div className="border-t border-line px-4 py-2.5">
          <MapLegend hub={Boolean(map.hub)} />
        </div>
        <CardFooter>
          Positions come from each server&apos;s location.{" "}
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
