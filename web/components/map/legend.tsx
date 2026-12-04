import { StateBadge } from "@/components/board/state";

const item = "inline-flex flex-wrap items-center gap-2";
const swatch = "h-2 w-6 overflow-visible";

const STATES = ["in_sync", "drifted", "missing", "stale"];

// What the lines and marks on the map mean.
export const MapLegend = ({ hub }: { hub: boolean }) => {
  return (
    <div className="flex flex-wrap items-center gap-x-5 gap-y-2 text-xs font-normal text-ink-muted">
      <span className={item}>
        <svg viewBox="0 0 24 8" className={swatch} aria-hidden="true">
          <path d="M1 4 H23" data-map-link="" />
        </svg>
        Runs the same service
      </span>
      {hub && (
        <>
          <span className={item}>
            <svg viewBox="0 0 24 8" className={swatch} aria-hidden="true">
              <path d="M1 4 H23" data-flow="report" data-live="" />
            </svg>
            Agent reports
          </span>
          <span className={item}>
            <svg viewBox="0 0 24 8" className={swatch} aria-hidden="true">
              <path d="M1 4 H23" data-flow="deploy" data-live="" />
            </svg>
            Deploy in progress
          </span>
        </>
      )}
      <span className={item}>
        Worst state per place:
        {STATES.map((state) => (
          <StateBadge key={state} state={state} />
        ))}
      </span>
    </div>
  );
};
