import { Icon, iconOf } from "@/components/icon";
import { Chip } from "@/components/ui/chip";
import { StatusBadge } from "@/components/ui/status";
import { NoValue } from "@/components/ui/text";
import type { components } from "@/lib/api/schema";
import { cx } from "@/lib/cx";
import { LABELS, MEANINGS, STATES } from "@/lib/drift";
import { driftLook } from "@/lib/states";

type Board = components["schemas"]["Board"];
type BoardService = components["schemas"]["BoardService"];
type BoardServer = components["schemas"]["BoardServer"];
type BoardCell = components["schemas"]["BoardCell"];

// A drift state as an icon and a word: never colour alone.
export const StateBadge = ({ state }: { state: string | null | undefined }) => {
  if (!state) return <NoValue label="Nothing here" />;
  return <StatusBadge {...driftLook(state)} />;
};

// A version cell's look: a border that differs per state, so colour is
// never the only cue (solid in sync, thick drifted, dashed missing, dotted
// stray, dashed and grey when stale or unknown), and the state's tint.
const cellLook: Record<string, { border: string; tint: string }> = {
  in_sync: { border: "border", tint: "border-ok-line bg-ok-soft text-ok" },
  drifted: {
    border: "border-2",
    tint: "border-warn-line bg-warn-soft text-warn"
  },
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

// A cell the state filter doesn't pick keeps its border, so its state still
// shows, but drops the tint for a quiet grey whose text stays readable.
const cellClass = (state: string, { fit = true, dim = false } = {}) => {
  const look = cellLook[state] ?? cellLook.unknown;
  return cx(
    fit && "max-w-24",
    "inline-flex h-5.5 items-center gap-1 overflow-hidden rounded-sm px-1.5 font-mono text-2xs whitespace-nowrap icons:size-3 icons:shrink-0 icons:stroke-2",
    look?.border,
    dim ? "border-line bg-surface text-ink-muted" : look?.tint
  );
};

// Versions show their first 7 characters, as a commit does everywhere else.
const SHORT = 7;

// One service on one server: an icon and the version it runs, or what is
// wrong. Screen readers hear the whole sentence the tooltip shows.
export const VersionCell = ({
  cell,
  service,
  server,
  dim = false
}: {
  cell: BoardCell;
  service?: BoardService;
  server?: BoardServer;
  // Outside the state filter: shown quietly.
  dim?: boolean;
}) => {
  const word = (LABELS[cell.state] ?? cell.state).toLowerCase();
  const running = cell.versions.join(", ");
  const text =
    cell.state === "in_sync"
      ? (cell.version ?? "—")
      : cell.state === "drifted"
        ? (cell.versions[0] ?? "")
        : word;
  const title = `${service?.name ?? "Service"} on ${server?.name ?? "server"}: ${word}${running ? `, runs ${running}` : ""}${cell.state === "drifted" && cell.release ? `, should run ${cell.release}` : ""}`;
  return (
    <span
      className={cellClass(cell.state, { dim })}
      data-cell=""
      data-tooltip={title}
    >
      <span className="sr-only">{title}</span>
      <Icon name={iconOf(cell.state)} />
      <span className="overflow-hidden text-ellipsis" aria-hidden="true">
        {text.slice(0, SHORT)}
      </span>
    </span>
  );
};

// The key under the board: each state's cell look, with what it means on
// hover.
export const CellKey = () => {
  const shown = ["in_sync", "drifted", "missing", "stray", "stale"];
  const words: Record<string, string> = {
    in_sync: "solid · in sync",
    drifted: "thick · drifted",
    missing: "dashed · missing",
    stray: "dotted · stray",
    stale: "grey · stale"
  };
  return (
    <div className="flex flex-wrap items-center gap-4 border-t border-line px-4 py-2.5 text-xs text-ink-muted">
      <span>
        Cells show the version each server runs. Border style repeats the
        colour:
      </span>
      {shown.map((state) => (
        <span
          key={state}
          className={cellClass(state, { fit: false })}
          data-tooltip={MEANINGS[state]}
          // biome-ignore lint/a11y/noNoninteractiveTabindex: focus is how a keyboard reads what the state means
          tabIndex={0}
        >
          {words[state]}
        </span>
      ))}
    </div>
  );
};

// The state chips: All, then every state, each a filter. Unknown shows only
// when some cell is.
export const StateChips = ({
  board,
  href,
  note
}: {
  board: Board;
  href: (state: string | undefined) => string;
  // What the grid shows, at the far end.
  note?: React.ReactNode;
}) => {
  const total = Object.values(board.summary).reduce((a, b) => a + b, 0);
  return (
    // biome-ignore lint/a11y/useSemanticElements: a group of links, not form controls, so not a fieldset
    <div
      className="flex flex-wrap items-center gap-2 border-b border-line px-4 py-3"
      data-summary=""
      role="group"
      aria-label="Filter by state"
    >
      <Chip count={total} current={!board.state} href={href(undefined)}>
        All
      </Chip>
      {STATES.map((state) => {
        const count = board.summary[state] ?? 0;
        if (state === "unknown" && count === 0 && board.state !== state)
          return null;
        return (
          <Chip
            key={state}
            tone={driftLook(state).tone}
            count={count}
            current={board.state === state}
            href={href(board.state === state ? undefined : state)}
          >
            {LABELS[state] ?? state}
          </Chip>
        );
      })}
      {note && <span className="ms-auto text-xs text-ink-muted">{note}</span>}
    </div>
  );
};
