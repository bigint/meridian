"use client";

import { useQuery } from "@tanstack/react-query";
import { useSearchParams } from "next/navigation";
import { AutoRefresh } from "@/components/auto-refresh";
import { useFilter } from "@/components/board/filters";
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
import { queries } from "@/lib/api/queries";
import { LABELS } from "@/lib/drift";
import { ATTENTION, driftLook } from "@/lib/states";
import { pluralize } from "@/lib/text";
import { asId } from "@/lib/uuid";

const KEYS = ["project", "service", "region", "provider", "role"] as const;
const LABEL_KEYS = [
  ["region", "Region", "All regions"],
  ["provider", "Provider", "All providers"],
  ["role", "Role", "All roles"]
] as const;

// One filter of the map's bar: a select whose first option, for no filter,
// names what it filters, and whose chosen option says what it is ("Region:
// sgp"), so it needs no label beside it. It shows only when there is a
// choice to make, or a filter to undo, and stands out while set.
const Pick = ({
  name,
  noun,
  all,
  value,
  options,
  onChange
}: {
  name: string;
  noun: string;
  all: string;
  value: string | undefined;
  options: { value: string; label: string }[];
  onChange: (value: string | undefined) => void;
}) => {
  if (options.length < 2 && !value) return null;
  const known = !value || options.some((o) => o.value === value);
  return (
    <select
      name={name}
      aria-label={all}
      value={value ?? ""}
      data-set={value ? "" : undefined}
      className="data-set:border-accent data-set:bg-accent-soft"
      onChange={(e) => onChange(e.currentTarget.value || undefined)}
    >
      <option value="">{all}</option>
      {!known && <option value={value}>{`${noun}: ${value}`}</option>}
      {options.map((o) => (
        <option key={o.value} value={o.value}>
          {o.value === value ? `${noun}: ${o.label}` : o.label}
        </option>
      ))}
    </select>
  );
};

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
  const problems = [...ATTENTION]
    .map(
      (state) =>
        [state, map.sites.filter((s) => s.state === state).length] as const
    )
    .filter(([, n]) => n > 0);
  const deploying = map.sites.filter((s) => s.deploying).length;
  const serverCount = map.sites.reduce((n, s) => n + s.servers_count, 0);
  const silentPlaces = map.sites.filter((s) => s.stale);
  const filtered = Object.keys(map.filters).length > 0;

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

      <div className="flex flex-wrap items-center gap-x-4 gap-y-2">
        <form
          data-dense=""
          className="flex flex-wrap items-center gap-1.5"
          aria-label="Filter the map"
          onSubmit={(e) => e.preventDefault()}
        >
          {map.projects.length >= 2 && (
            <Pick
              name="project"
              noun="Project"
              all="All projects"
              value={query.project}
              options={map.projects.map((p) => ({
                value: String(p.id),
                label: p.name
              }))}
              onChange={(project) => filter({ project, service: undefined })}
            />
          )}
          <Pick
            name="service"
            noun="Service"
            all={`All services (${map.service_names.length})`}
            value={map.filters.service}
            options={map.service_names.map(({ service, count }) => ({
              value: service,
              label: count > 1 ? `${service} (${count})` : service
            }))}
            onChange={(service) => filter({ service })}
          />
          {LABEL_KEYS.map(([key, noun, all]) => (
            <Pick
              key={key}
              name={key}
              noun={noun}
              all={all}
              value={query[key]}
              options={(map.label_values[key] ?? []).map((v) => ({
                value: v,
                label: v
              }))}
              onChange={(value) => filter({ [key]: value })}
            />
          ))}
          {filtered && (
            <ButtonLink href="/map" variant="plain">
              <Icon name="close" />
              Clear
            </ButtonLink>
          )}
        </form>

        {/* biome-ignore lint/a11y/useSemanticElements: a row of state chips, not a form */}
        <div
          className="flex flex-wrap items-center gap-1.5 sm:ms-auto"
          role="group"
          aria-label="Places by state"
        >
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
      </div>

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
