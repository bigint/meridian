import { StatusBadge } from "@/components/ui/status";
import { REPORTING, SILENT } from "./world";

const item = "inline-flex flex-wrap items-center gap-2";
const swatch = "h-2 w-6 overflow-visible";

export const MapLegend = ({ hub }: { hub: boolean }) => {
  return (
    <div className="flex flex-wrap items-center gap-x-5 gap-y-2 text-xs font-normal text-ink-muted">
      {hub && (
        <span className={item}>
          <svg viewBox="0 0 24 8" className={swatch} aria-hidden="true">
            <path d="M1 4 H23" data-flow="" data-live="" />
          </svg>
          Agent reports
        </span>
      )}
      <span className={item}>
        Agents per place:
        <StatusBadge {...REPORTING} />
        <StatusBadge {...SILENT} />
      </span>
    </div>
  );
};
