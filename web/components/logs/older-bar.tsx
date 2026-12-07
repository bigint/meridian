import { Icon } from "@/components/icon";
import { Button } from "@/components/ui/button";
import { cx } from "@/lib/cx";
import type { OlderState } from "@/lib/logs/tail";

export const OlderBar = ({
  state,
  more,
  onLoad,
  note,
  children
}: {
  state: OlderState;
  more: boolean;
  onLoad: () => void;
  note: React.ReactNode;
  children?: React.ReactNode;
}) => {
  const loading = state === "loading";
  return (
    <div className="mb-1 flex flex-wrap items-center justify-center gap-2.5 border-b border-dashed border-line px-3.5 pt-0.5 pb-2 font-sans">
      {more && (
        <Button
          type="button"
          variant="plain"
          size="small"
          disabled={loading}
          onClick={onLoad}
        >
          <Icon
            name={loading ? "spinner" : "upload"}
            className={cx(loading && "motion-safe:animate-spin")}
          />
          {state === "failed" ? "Try again" : "Load older"}
        </Button>
      )}
      <span className="text-xs text-ink-muted">
        {state === "failed" ? "Meridian couldn't load older lines." : note}
      </span>
      {children}
    </div>
  );
};
