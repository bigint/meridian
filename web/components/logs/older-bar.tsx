import { Icon } from "@/components/icon";
import { Button } from "@/components/ui/button";
import { cx } from "@/lib/cx";

// Where a read of older lines stands.
export type OlderState = "idle" | "loading" | "failed";

// The bar above a log's oldest line: Load older while there are older lines
// to read, and a note on what is held. A failed read says so, and the
// button tries again. children sit after the note (a link to the explorer).
export const OlderBar = ({
  state,
  more,
  onLoad,
  note,
  children
}: {
  state: OlderState;
  // Whether there are older lines to read.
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
