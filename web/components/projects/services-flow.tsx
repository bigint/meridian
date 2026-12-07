import { cancellable } from "@/components/deployment-status";
import { Flag } from "@/components/flag";
import { Icon } from "@/components/icon";
import { Link } from "@/components/link";
import { TimeAgo } from "@/components/page";
import { Button, ButtonLink } from "@/components/ui/button";
import { Facts } from "@/components/ui/facts";
import { Truncate } from "@/components/ui/text";
import type { components } from "@/lib/api/schema";
import { cx } from "@/lib/cx";
import { deploymentLook, isBusy } from "@/lib/states";
import { pluralize } from "@/lib/text";
import { shortId } from "@/lib/uuid";
import type { ServiceSummary } from "./data";
import { Tile } from "./parts";
import {
  FIGURES,
  Figure,
  ShortSha,
  type Spark,
  StateMark,
  serviceIcon,
  sourceLine
} from "./service-parts";
import {
  groupByPlace,
  type Place,
  RolloutBar,
  rolloutOf,
  serversIn,
  troubled
} from "./where";

type ServiceLink = components["schemas"]["ServiceLink"];
type Deployment = components["schemas"]["Deployment"];
type Cell = components["schemas"]["BoardCell"];

// One service as the Services tab shows it.
export type ServiceRow = {
  service: ServiceSummary;
  // Its newest deployment.
  latest: Deployment | undefined;
  // The servers it is placed on.
  cells: Cell[];
  spark: Spark | null;
};

// The most flags a card shows before it counts the rest.
const SHOWN_FLAGS = 3;

// Where a service runs, in one line: each place's flag, then the one
// place's name or how many places, and how many servers.
const RunsOn = ({
  service,
  cells,
  places
}: {
  service: ServiceSummary;
  cells: Cell[];
  places: Map<string, Place>;
}) => {
  if (cells.length === 0) {
    return <span className="text-xs text-ink-muted">Nowhere yet</span>;
  }
  const groups = groupByPlace(
    cells.map((c) => c.server_id),
    places
  );
  const trouble = cells.filter(troubled).length;
  const where =
    groups.length === 1
      ? groups[0]?.place.name
      : groups.length > 1
        ? pluralize(groups.length, "place")
        : null;
  return (
    <Link
      href={`/services/${service.id}/settings/deploy`}
      className="flex min-w-0 items-center gap-1.5 text-xs text-ink-muted no-underline"
      data-tooltip={groups.map((g) => g.place.name).join(", ") || undefined}
    >
      <Flags places={groups.map((g) => g.place)} />
      <span className="truncate">
        {where && <span className="text-ink">{where}</span>}
        {where && " · "}
        {pluralize(cells.length, "server")}
        {trouble > 0 && (
          <span className="text-warn"> · {trouble} need a look</span>
        )}
      </span>
    </Link>
  );
};

// The flags of the places a service runs in, the first few.
const Flags = ({ places }: { places: Place[] }) => {
  return places
    .slice(0, SHOWN_FLAGS)
    .map(
      (place) => place.country && <Flag key={place.key} code={place.country} />
    );
};

// The drawing's measures, in px.
const CARD_W = 240;
const CARD_H = 112;
const GAP_X = 80;
// Room between rows for a line's variable names, or a domain above a card.
const GAP_Y = 80;
const PILL_H = 28;
const EDGE = 16;
// The most cards a row holds before it wraps.
const PER_ROW = 4;

type Box = { x: number; y: number };

// Where each service sits. A public service starts a row at the top; one
// its variables reach sits a row below the lowest that reaches it. Within a
// row, a service sits under the ones that reach it, as near as it can.
const layout = (rows: ServiceRow[], links: ServiceLink[]) => {
  const ids = rows.map((r) => r.service.id);
  const open = new Set(
    rows.filter((r) => r.service.domain).map((r) => r.service.id)
  );
  const depth = new Map(ids.map((id) => [id, 0]));
  // As many passes as services: a loop stops growing past it.
  for (let pass = 0; pass < ids.length; pass++) {
    for (const l of links) {
      if (open.has(l.to) || l.from === l.to) continue;
      const next = Math.min((depth.get(l.from) ?? 0) + 1, ids.length - 1);
      if (next > (depth.get(l.to) ?? 0)) depth.set(l.to, next);
    }
  }
  const layers: string[][] = [];
  for (const id of ids) {
    const d = depth.get(id) ?? 0;
    layers[d] = [...(layers[d] ?? []), id];
  }
  const lines: string[][] = [];
  const column = new Map<string, number>();
  for (const layer of layers.filter(Boolean)) {
    // Under the services that reach it: the mean of their columns.
    const pull = (id: string) => {
      const from = links
        .filter((l) => l.to === id && column.has(l.from))
        .map((l) => column.get(l.from) ?? 0);
      return from.length
        ? from.reduce((a, b) => a + b, 0) / from.length
        : Number.POSITIVE_INFINITY;
    };
    // A service that reaches another of its own row sits left of it.
    const inRow = (id: string) =>
      links.filter((l) => l.from === id && layer.includes(l.to)).length;
    const sorted = [...layer].sort(
      (a, b) => pull(a) - pull(b) || inRow(b) - inRow(a)
    );
    for (let i = 0; i < sorted.length; i += PER_ROW) {
      const line = sorted.slice(i, i + PER_ROW);
      line.forEach((id, j) => {
        column.set(id, j + (PER_ROW - line.length) / 2);
      });
      lines.push(line);
    }
  }
  const widest = Math.max(1, ...lines.map((l) => l.length));
  const width = widest * CARD_W + (widest - 1) * GAP_X + EDGE * 2;
  const top = open.size > 0 ? EDGE + PILL_H + 32 : EDGE;
  const boxes = new Map<string, Box>();
  lines.forEach((line, row) => {
    const span = line.length * CARD_W + (line.length - 1) * GAP_X;
    const left = (width - span) / 2;
    line.forEach((id, j) => {
      boxes.set(id, {
        x: left + j * (CARD_W + GAP_X),
        y: top + row * (CARD_H + GAP_Y)
      });
    });
  });
  const height = top + lines.length * (CARD_H + GAP_Y) - GAP_Y + EDGE;
  return { boxes, width, height };
};

// A line from one card to another: down from the bottom of one to the top
// of the next, or across between their sides when they share a row.
const route = (a: Box, b: Box) => {
  if (b.y > a.y) {
    const from = { x: a.x + CARD_W / 2, y: a.y + CARD_H };
    const to = { x: b.x + CARD_W / 2, y: b.y };
    const bend = (to.y - from.y) / 2;
    return {
      d: `M${from.x} ${from.y} C${from.x} ${from.y + bend} ${to.x} ${to.y - bend} ${to.x} ${to.y}`,
      mid: { x: (from.x + to.x) / 2, y: (from.y + to.y) / 2 }
    };
  }
  const right = b.x > a.x;
  const from = { x: right ? a.x + CARD_W : a.x, y: a.y + CARD_H / 2 };
  const to = { x: right ? b.x : b.x + CARD_W, y: b.y + CARD_H / 2 };
  const bend = (to.x - from.x) / 2;
  return {
    d: `M${from.x} ${from.y} C${from.x + bend} ${from.y} ${to.x - bend} ${to.y} ${to.x} ${to.y}`,
    mid: { x: (from.x + to.x) / 2, y: (from.y + to.y) / 2 }
  };
};

// Where a service comes from, short enough for a card: its image, or its
// root directory, else its branch.
const shortSource = (service: ServiceRow["service"]): string => {
  const src = service.source;
  if (src.kind === "image") return src.image ?? "";
  return src.root_dir && src.root_dir !== "/"
    ? src.root_dir
    : (src.branch ?? "");
};

// One service on the drawing: its name and state, where it comes from, and
// where it runs. Choosing it shows it in the panel beside.
const Node = ({
  row,
  box,
  places,
  chosen,
  onChoose
}: {
  row: ServiceRow;
  box: Box;
  places: Map<string, Place>;
  chosen: boolean;
  onChoose: () => void;
}) => {
  const { service, latest } = row;
  const busy = isBusy(service.status);
  const version = latest?.commit_sha?.slice(0, 7);
  return (
    <div
      className={cx(
        "absolute flex flex-col gap-1.5 rounded-lg border bg-canvas p-3 text-start transition-colors",
        chosen
          ? "border-ink-muted bg-surface"
          : "border-line-strong hover:border-ink-subtle"
      )}
      style={{ left: box.x, top: box.y, width: CARD_W, height: CARD_H }}
    >
      <button
        type="button"
        aria-pressed={chosen}
        onClick={onChoose}
        className="absolute inset-0 cursor-pointer rounded-lg"
        aria-label={`Show ${service.name}`}
      />
      <span className="flex items-center gap-2 text-sm">
        <Icon name={serviceIcon(service)} className="text-ink-muted" />
        <span className="truncate font-semibold">{service.name}</span>
        <span className="relative ms-auto flex items-center gap-1.5 text-xs">
          {busy && (
            <span className="text-info">
              {deploymentLook(service.status ?? "queued").label}
            </span>
          )}
          <StateMark service={service} />
        </span>
      </span>
      <Truncate
        text={[shortSource(service), version].filter(Boolean).join(" · ")}
        mono
        className="text-xs text-ink-muted"
      />
      <span className="relative mt-auto w-fit">
        <RunsOn service={service} cells={row.cells} places={places} />
      </span>
    </div>
  );
};

// The services as a drawing: each a card, with a line where one's variables
// name another at its private name, and its domain above a public one.
const Drawing = ({
  rows,
  links,
  places,
  chosen,
  onChoose
}: {
  rows: ServiceRow[];
  links: ServiceLink[];
  places: Map<string, Place>;
  chosen: string | null;
  onChoose: (id: string) => void;
}) => {
  const { boxes, width, height } = layout(rows, links);
  const name = (id: string) =>
    rows.find((r) => r.service.id === id)?.service.name ?? "";
  const drawn = links.flatMap((l) => {
    const a = boxes.get(l.from);
    const b = boxes.get(l.to);
    return a && b && l.from !== l.to ? [{ link: l, ...route(a, b) }] : [];
  });
  return (
    <div className="overflow-x-auto px-4 py-2">
      <div className="relative mx-auto" style={{ width, height }}>
        <svg
          className="pointer-events-none absolute inset-0 overflow-visible"
          width={width}
          height={height}
          aria-hidden="true"
        >
          <defs>
            <marker
              id="flow-head"
              viewBox="0 0 10 10"
              refX="9"
              refY="5"
              markerWidth="7"
              markerHeight="7"
              orient="auto-start-reverse"
            >
              <path d="M0 0L10 5L0 10z" className="fill-ink-subtle" />
            </marker>
          </defs>
          {drawn.map(({ link, d }) => (
            <path
              key={`${link.from}-${link.to}`}
              d={d}
              fill="none"
              strokeWidth={1.5}
              markerEnd="url(#flow-head)"
              className={cx(
                chosen && (link.from === chosen || link.to === chosen)
                  ? "stroke-ink-muted"
                  : "stroke-ink-subtle"
              )}
            />
          ))}
          {rows.map(({ service }) => {
            const box = boxes.get(service.id);
            if (!box || !service.domain) return null;
            const x = box.x + CARD_W / 2;
            return (
              <path
                key={service.id}
                d={`M${x} ${box.y - 32} L${x} ${box.y}`}
                strokeWidth={1.5}
                markerEnd="url(#flow-head)"
                className="stroke-ink-subtle"
              />
            );
          })}
        </svg>
        {rows.map(({ service }) => {
          const box = boxes.get(service.id);
          if (!box || !service.domain) return null;
          return (
            <a
              key={service.id}
              href={`https://${service.domain}`}
              className="absolute flex items-center gap-2 rounded-md bg-surface px-2.5 text-xs text-ink-muted hover:text-ink"
              style={{
                left: box.x,
                top: box.y - 32 - PILL_H,
                width: CARD_W,
                height: PILL_H
              }}
            >
              <Icon name="globe" size={14} />
              <span className="truncate text-ink">{service.domain}</span>
            </a>
          );
        })}
        {drawn.map(({ link, mid }) => (
          <span
            key={`${link.from}-${link.to}`}
            className="absolute -translate-x-1/2 -translate-y-1/2 rounded-sm bg-canvas px-1 font-mono text-[11px] whitespace-nowrap text-ink-muted"
            style={{ left: mid.x, top: mid.y }}
            data-tooltip={`${name(link.from)} reaches ${name(link.to)} through ${link.variables.join(", ")}`}
          >
            {link.variables.length > 2
              ? `${link.variables.slice(0, 2).join(", ")} +${link.variables.length - 2}`
              : link.variables.join(", ")}
          </span>
        ))}
        {rows.map((row) => {
          const box = boxes.get(row.service.id);
          if (!box) return null;
          return (
            <Node
              key={row.service.id}
              row={row}
              box={box}
              places={places}
              chosen={chosen === row.service.id}
              onChoose={() => onChoose(row.service.id)}
            />
          );
        })}
      </div>
    </div>
  );
};

// How many places a deploy's place list names before it counts the rest.
const SHOWN_PLACES = 6;

// A deploy on its way: its commit, how far it has gone out, and where.
const Rollout = ({
  row,
  places,
  onCancel,
  cancelling
}: {
  row: ServiceRow;
  places: Map<string, Place>;
  onCancel: (id: string) => void;
  cancelling: boolean;
}) => {
  const latest = row.latest;
  if (!latest) return null;
  const look = deploymentLook(latest.status);
  const rollout = rolloutOf(latest, row.cells);
  const live = rollout.live.length;
  const waiting = rollout.waiting.length;
  const groups = groupByPlace([...rollout.live, ...rollout.waiting], places);
  const message = latest.commit_message?.split("\n")[0] ?? "";
  return (
    <div className="flex flex-col gap-3 border-b border-line p-4">
      <div className="flex items-center gap-2 text-sm">
        <Icon name="spinner" className="text-info motion-safe:animate-spin" />
        <span className="font-medium text-info">
          {look.label} #{shortId(latest.id)}
        </span>
        <span className="ms-auto text-xs text-ink-muted">
          <TimeAgo time={latest.created_at} />
        </span>
      </div>
      {(latest.commit_sha || message) && (
        <p className="flex min-w-0 items-center gap-2 text-sm">
          {latest.commit_sha && (
            <span className="text-ink-muted">
              <ShortSha sha={latest.commit_sha} />
            </span>
          )}
          {message && <Truncate text={message} />}
        </p>
      )}
      {live + waiting > 0 && (
        <>
          <div className="flex flex-col gap-2">
            <RolloutBar rollout={rollout} />
            <p className="flex gap-3 text-xs">
              <span>
                <b className="font-semibold">{live}</b>{" "}
                <span className="text-ink-muted">on the new version</span>
              </span>
              <span>
                <b className="font-semibold">{waiting}</b>{" "}
                <span className="text-ink-muted">to go</span>
              </span>
              <span className="ms-auto text-ink-muted">
                of {pluralize(live + waiting, "server")}
              </span>
            </p>
          </div>
          {groups.length > 0 && (
            <ul className="flex flex-col gap-1 text-xs">
              {groups.slice(0, SHOWN_PLACES).map(({ place, ids }) => {
                const done = ids.filter((id) => rollout.live.includes(id));
                const all = done.length === ids.length;
                return (
                  <li key={place.key} className="flex items-center gap-2">
                    {place.country && <Flag code={place.country} />}
                    {place.name}
                    <span className="text-ink-muted">
                      {pluralize(ids.length, "server")}
                    </span>
                    <span
                      className={cx(
                        "ms-auto",
                        all ? "text-info" : "text-ink-muted"
                      )}
                    >
                      {all
                        ? "New version"
                        : done.length > 0
                          ? `${done.length} of ${ids.length}`
                          : "Waiting"}
                    </span>
                  </li>
                );
              })}
              {groups.length > SHOWN_PLACES && (
                <li className="text-ink-muted">
                  and {pluralize(groups.length - SHOWN_PLACES, "more place")}
                </li>
              )}
            </ul>
          )}
        </>
      )}
      <div className="flex gap-2">
        <ButtonLink href={`/deployments/${latest.id}`} size="small">
          Build log
        </ButtonLink>
        {cancellable(latest.status) && (
          <Button
            type="button"
            size="small"
            disabled={cancelling}
            onClick={() => onCancel(latest.id)}
          >
            Cancel
          </Button>
        )}
      </div>
    </div>
  );
};

// The chosen service, beside the drawing: its deploy on its way, where to
// reach it, where it runs, and its figures now.
const Panel = ({
  row,
  places,
  step,
  onCancel,
  cancelling
}: {
  row: ServiceRow;
  places: Map<string, Place>;
  step: number | undefined;
  onCancel: (id: string) => void;
  cancelling: boolean;
}) => {
  const { service, latest } = row;
  const href = `/services/${service.id}`;
  return (
    <aside
      aria-label={service.name}
      className="flex min-w-0 flex-1 basis-72 flex-col self-start rounded-card border border-line lg:max-w-sm"
    >
      <div className="flex items-start gap-3 border-b border-line p-4">
        <Tile icon={serviceIcon(service)} />
        <div className="flex min-w-0 flex-1 flex-col">
          <h2 className="text-base font-semibold">{service.name}</h2>
          <Truncate
            text={sourceLine(service.source)}
            mono
            className="text-xs text-ink-muted"
          />
        </div>
        <ButtonLink href={href} size="icon" aria-label={`Open ${service.name}`}>
          <Icon name="next" />
        </ButtonLink>
      </div>
      {isBusy(service.status) && latest && isBusy(latest.status) && (
        <Rollout
          row={row}
          places={places}
          onCancel={onCancel}
          cancelling={cancelling}
        />
      )}
      <Facts className="border-b border-line p-4">
        <dt>Domain</dt>
        <dd>
          {service.domain ? (
            <a href={`https://${service.domain}`}>{service.domain}</a>
          ) : (
            <span className="text-ink-muted">None</span>
          )}
        </dd>
        <dt>Private</dt>
        <dd className="font-mono text-xs leading-5">
          {service.name}.meridian.internal
          <wbr />:{service.port}
        </dd>
        <dt>Runs on</dt>
        <dd>
          {row.cells.length > 0 ? (
            <Link
              href={`${href}/settings/deploy`}
              className="inline-flex items-center gap-1.5"
            >
              <Flags
                places={groupByPlace(
                  row.cells.map((c) => c.server_id),
                  places
                ).map((g) => g.place)}
              />
              {serversIn(
                row.cells.map((c) => c.server_id),
                places
              )}
            </Link>
          ) : (
            <span className="text-ink-muted">Nowhere yet</span>
          )}
        </dd>
        {latest && !isBusy(latest.status) && (
          <>
            <dt>Last deploy</dt>
            <dd className="flex min-w-0 items-center gap-2">
              <Link href={`/deployments/${latest.id}`}>
                {deploymentLook(latest.status).label}
              </Link>
              <span className="text-ink-muted">
                <TimeAgo time={latest.created_at} />
              </span>
            </dd>
          </>
        )}
      </Facts>
      {row.spark && (
        <dl className="grid grid-cols-3 gap-3 border-b border-line p-4 text-sm">
          {FIGURES.map(([label, key, unit]) => (
            <div key={label} className="flex min-w-0 flex-col gap-0.5">
              <dt className="text-xs text-ink-muted">{label}</dt>
              <dd className="font-medium">
                <Figure line={row.spark?.[key]} unit={unit} step={step} />
              </dd>
            </div>
          ))}
        </dl>
      )}
      <div className="flex flex-wrap gap-2 p-4">
        <ButtonLink href={`${href}/logs`} size="small">
          Logs
        </ButtonLink>
        <ButtonLink href={`${href}/variables`} size="small">
          Variables
        </ButtonLink>
        <ButtonLink href={`${href}/settings`} size="small">
          Settings
        </ButtonLink>
      </div>
    </aside>
  );
};

// The services as a drawing of how they reach each other, with the chosen
// one in a panel beside it.
export const ServicesFlow = ({
  rows,
  links,
  places,
  step,
  chosen,
  onChoose,
  onCancel,
  cancelling
}: {
  rows: ServiceRow[];
  links: ServiceLink[];
  places: Map<string, Place>;
  step: number | undefined;
  chosen: string | null;
  onChoose: (id: string) => void;
  onCancel: (id: string) => void;
  cancelling: boolean;
}) => {
  const row = rows.find((r) => r.service.id === chosen) ?? rows[0];
  return (
    <div className="flex flex-wrap items-start gap-4">
      <div className="flex min-w-0 flex-[999_1_36rem] flex-col">
        <Drawing
          rows={rows}
          links={links}
          places={places}
          chosen={row?.service.id ?? null}
          onChoose={onChoose}
        />
        <p className="px-4 pt-2 text-xs text-ink-muted">
          A line is a variable that names another service at{" "}
          <span className="font-mono">name.meridian.internal</span>. Choose a
          service to see it beside.
        </p>
      </div>
      {row && (
        <Panel
          row={row}
          places={places}
          step={step}
          onCancel={onCancel}
          cancelling={cancelling}
        />
      )}
    </div>
  );
};
