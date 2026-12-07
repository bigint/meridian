import { Fragment } from "react";
import { PinnedImage } from "@/components/deployment/image";
import { cancellable } from "@/components/deployment-status";
import { Link } from "@/components/link";
import { TimeAgo } from "@/components/page";
import { Button } from "@/components/ui/button";
import { Table, TableWrap } from "@/components/ui/table";
import { Truncate } from "@/components/ui/text";
import type { components } from "@/lib/api/schema";
import { deploymentLook, isBusy } from "@/lib/states";
import { pluralize } from "@/lib/text";
import { shortId } from "@/lib/uuid";
import type { ServiceSummary } from "./data";
import {
  FIGURES,
  Figure,
  privateAddress,
  ShortSha,
  type Spark,
  StateMark,
  sourceLine
} from "./service-parts";
import {
  groupByPlace,
  type Place,
  PlacesMap,
  RolloutBar,
  rolloutOf,
  runDots,
  troubled
} from "./where";

type Deployment = components["schemas"]["Deployment"];
type Cell = components["schemas"]["BoardCell"];

// One service as the Services tab shows it, in either view.
export type ServiceRow = {
  service: ServiceSummary;
  // Its newest deployment.
  latest: Deployment | undefined;
  // The servers it is placed on.
  cells: Cell[];
  spark: Spark | null;
};

const COLUMNS = 7;

// Where a service runs, small: a map with a dot on each place, and how many
// servers and places, or the one place's name.
export const RunsOn = ({
  service,
  cells,
  places,
  width = "w-14"
}: {
  service: ServiceSummary;
  cells: Cell[];
  places: Map<string, Place>;
  width?: string;
}) => {
  if (cells.length === 0) {
    return <span className="text-xs text-ink-muted">Nowhere yet</span>;
  }
  const groups = groupByPlace(
    cells.map((c) => c.server_id),
    places
  );
  const names = groups.map((g) => g.place.name);
  const trouble = cells.filter(troubled).length;
  return (
    <Link
      href={`/services/${service.id}/settings/deploy`}
      className="flex items-center gap-2.5 text-xs no-underline"
      data-tooltip={names.join(", ") || undefined}
    >
      <PlacesMap
        dots={runDots(cells, places)}
        label={names.length ? `Runs in ${names.join(", ")}` : "No location"}
        size={40}
        className={width}
      />
      <span className="flex flex-col leading-4">
        <span className="text-ink">{pluralize(cells.length, "server")}</span>
        {trouble > 0 ? (
          <span className="text-warn">{trouble} need a look</span>
        ) : (
          <span className="text-ink-muted">
            {groups.length === 1
              ? groups[0]?.place.name
              : groups.length > 1
                ? pluralize(groups.length, "place")
                : service.volume
                  ? "Volume"
                  : "No location"}
          </span>
        )}
      </span>
    </Link>
  );
};

// A service's newest deploy in one line: its commit or image, and when.
const LastDeploy = ({ latest }: { latest: Deployment | undefined }) => {
  if (!latest) return <span className="text-ink-muted">No deploys yet</span>;
  const message = latest.commit_message?.split("\n")[0] ?? "";
  return (
    <div className="flex max-w-64 items-center gap-2 text-ink">
      {latest.commit_sha ? (
        <>
          <span className="text-ink-muted">
            <ShortSha sha={latest.commit_sha} />
          </span>
          {message && <Truncate text={message} className="flex-1" />}
        </>
      ) : (
        latest.image && <PinnedImage image={latest.image} className="flex-1" />
      )}
      <span className="ms-auto shrink-0 text-ink-muted">
        <TimeAgo time={latest.created_at} />
      </span>
    </div>
  );
};

// The line under a deploying service: how far its deploy has gone out.
const RolloutRow = ({
  row,
  latest,
  onCancel,
  cancelling
}: {
  row: ServiceRow;
  latest: Deployment;
  onCancel: (id: string) => void;
  cancelling: boolean;
}) => {
  const rollout = rolloutOf(latest, row.cells);
  const total = rollout.live.length + rollout.waiting.length;
  const look = deploymentLook(latest.status);
  const message = latest.commit_message?.split("\n")[0] ?? "";
  return (
    <tr className="bg-surface">
      <td colSpan={COLUMNS} className="border-t-0! pt-0! ps-10!">
        <div className="flex flex-wrap items-center gap-x-4 gap-y-2 text-xs">
          <RolloutBar rollout={rollout} className="w-40" />
          <span className="flex min-w-0 items-center gap-2 text-ink">
            <Link href={`/deployments/${latest.id}`} className="font-medium">
              #{shortId(latest.id)}
            </Link>
            {latest.commit_sha && (
              <span className="text-ink-muted">
                <ShortSha sha={latest.commit_sha} />
              </span>
            )}
            {message && <Truncate text={message} className="max-w-80" />}
          </span>
          <span>
            {latest.status === "deploying"
              ? `On ${rollout.live.length} of ${pluralize(total, "server")}`
              : look.label}
          </span>
          <span className="ms-auto flex items-center gap-3">
            <Link href={`/deployments/${latest.id}`}>Build log</Link>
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
          </span>
        </div>
      </td>
    </tr>
  );
};

const Group = ({
  title,
  note,
  rows,
  places,
  step,
  onCancel,
  cancelling
}: {
  title: string;
  note: string;
  rows: ServiceRow[];
  places: Map<string, Place>;
  step: number | undefined;
  onCancel: (id: string) => void;
  cancelling: boolean;
}) => {
  if (rows.length === 0) return null;
  return (
    <tbody>
      <tr className="hover:bg-transparent!">
        <th
          colSpan={COLUMNS}
          scope="colgroup"
          className="pt-4! pb-1.5! text-start text-xs font-medium text-ink-muted!"
        >
          {title} <span className="font-normal text-ink-faint">· {note}</span>
        </th>
      </tr>
      {rows.map((row) => {
        const { service, latest } = row;
        const busy = isBusy(service.status) && latest && isBusy(latest.status);
        return (
          <Fragment key={service.id}>
            <tr className={busy ? "bg-surface" : undefined}>
              <th scope="row" className="text-start font-normal!">
                <div className="flex items-center gap-2.5">
                  <span className="grid w-3.5 shrink-0 place-items-center">
                    <StateMark service={service} />
                  </span>
                  <div className="flex min-w-0 flex-col">
                    <Link
                      href={`/services/${service.id}`}
                      className="font-semibold text-ink"
                    >
                      {service.name}
                    </Link>
                    <Truncate
                      text={sourceLine(service.source)}
                      mono
                      className="max-w-48 text-xs text-ink-muted"
                    />
                  </div>
                </div>
              </th>
              <td>
                <div className="flex max-w-64 min-w-0 flex-col">
                  {service.domain ? (
                    <a
                      href={`https://${service.domain}`}
                      className="truncate text-ink underline decoration-ink-subtle underline-offset-2"
                    >
                      {service.domain}
                    </a>
                  ) : (
                    <span className="font-mono text-xs text-ink">
                      {privateAddress(service)}
                    </span>
                  )}
                  <span
                    className={
                      service.domain
                        ? "font-mono text-xs text-ink-muted"
                        : "text-xs text-ink-muted"
                    }
                  >
                    {service.domain ? privateAddress(service) : "No domain"}
                  </span>
                </div>
              </td>
              <td>
                <RunsOn service={service} cells={row.cells} places={places} />
              </td>
              {FIGURES.map(([label, key, unit]) => (
                <td key={label} className="text-end whitespace-nowrap text-ink">
                  {row.spark ? (
                    <Figure line={row.spark[key]} unit={unit} step={step} />
                  ) : (
                    <span className="text-ink-muted">—</span>
                  )}
                </td>
              ))}
              <td>
                <LastDeploy latest={latest} />
              </td>
            </tr>
            {busy && latest && (
              <RolloutRow
                row={row}
                latest={latest}
                onCancel={onCancel}
                cancelling={cancelling}
              />
            )}
          </Fragment>
        );
      })}
    </tbody>
  );
};

// The services as one table: public ones first, then the ones only their
// project reaches. Their figures are now, added up across servers.
export const ServicesList = ({
  rows,
  places,
  step,
  onCancel,
  cancelling
}: {
  rows: ServiceRow[];
  places: Map<string, Place>;
  step: number | undefined;
  onCancel: (id: string) => void;
  cancelling: boolean;
}) => {
  const open = rows.filter((r) => r.service.domain);
  const closed = rows.filter((r) => !r.service.domain);
  const shared = { places, step, onCancel, cancelling };
  return (
    <TableWrap flush>
      <Table className="w-full min-w-250">
        <thead>
          <tr>
            <th scope="col" className="text-start">
              Service
            </th>
            <th scope="col" className="text-start">
              Address
            </th>
            <th scope="col" className="text-start">
              Runs on
            </th>
            {FIGURES.map(([label]) => (
              <th key={label} scope="col" className="text-end">
                {label}
              </th>
            ))}
            <th scope="col" className="text-start">
              Last deploy
            </th>
          </tr>
        </thead>
        <Group
          title="Public"
          note="served on a domain"
          rows={open}
          {...shared}
        />
        <Group
          title="Private"
          note="reached at name.meridian.internal"
          rows={closed}
          {...shared}
        />
      </Table>
    </TableWrap>
  );
};
