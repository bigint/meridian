import { Icon, iconOf } from "@/components/icon";
import { StatusBadge } from "@/components/ui/status";
import type { components } from "@/lib/api/schema";
import { cx } from "@/lib/cx";
import { LABELS } from "@/lib/drift";
import { driftLook } from "@/lib/states";

type BoardService = components["schemas"]["BoardService"];
type BoardServer = components["schemas"]["BoardServer"];
type BoardCell = components["schemas"]["BoardCell"];

// A drift state as an icon and a word: never colour alone.
export const StateBadge = ({ state }: { state: string }) => (
  <StatusBadge {...driftLook(state)} />
);

// A version cell's look: a border that differs per state, so colour is
// never the only cue (solid in sync, dashed missing, dotted stray, dashed
// and grey when stale or unknown), and the state's tint.
const cellLook: Record<string, { border: string; tint: string }> = {
  in_sync: { border: "border", tint: "border-ok-line bg-ok-soft text-ok" },
  missing: {
    border: "border border-dashed",
    tint: "border-bad-line bg-bad-soft text-bad"
  },
  stray: {
    border: "border border-dotted",
    tint: "border-info-line bg-info-soft text-info"
  },
  stale: {
    border: "border border-dashed",
    tint: "border-mute-line bg-mute-soft text-mute"
  },
  unknown: {
    border: "border border-dashed",
    tint: "border-mute-line bg-mute-soft text-mute"
  }
};

const cellClass = (state: string) => {
  const look = cellLook[state] ?? cellLook.unknown;
  return cx(
    "inline-flex h-5.5 max-w-24 items-center gap-1 overflow-hidden rounded-sm px-1.5 font-mono text-2xs whitespace-nowrap icons:size-3 icons:shrink-0 icons:stroke-2",
    look?.border,
    look?.tint
  );
};

// Versions show their first 7 characters, as a commit does everywhere else.
const SHORT = 7;

// One service on one server: an icon and the version it runs, or what is
// wrong. Screen readers hear the whole sentence the tooltip shows.
export const VersionCell = ({
  cell,
  service,
  server
}: {
  cell: BoardCell;
  service?: BoardService;
  server?: BoardServer;
}) => {
  const word = (LABELS[cell.state] ?? cell.state).toLowerCase();
  const running = cell.versions.join(", ");
  const text = cell.state === "in_sync" ? (cell.version ?? "—") : word;
  const title = `${service?.name ?? "Service"} on ${server?.name ?? "server"}: ${word}${running ? `, runs ${running}` : ""}`;
  return (
    <span className={cellClass(cell.state)} data-tooltip={title}>
      <span className="sr-only">{title}</span>
      <Icon name={iconOf(cell.state)} />
      <span className="overflow-hidden text-ellipsis" aria-hidden="true">
        {text.slice(0, SHORT)}
      </span>
    </span>
  );
};
