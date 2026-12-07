import { Icon } from "@/components/icon";
import { Button } from "@/components/ui/button";
import { LivePill } from "@/components/ui/live-pill";
import { pluralize } from "@/lib/text";
import { useCopy } from "@/lib/use-copy";
import { LIVE_EVERY } from "./use-live";

export const ResultHead = ({
  title,
  unavailable,
  problem,
  total,
  spinning,
  following
}: {
  title: string;
  unavailable: boolean;
  problem: boolean;
  total: number | null;
  spinning: boolean;
  following: boolean;
}) => {
  const { copied: linkCopied, copy } = useCopy(2000);
  return (
    <div className="flex flex-wrap items-center justify-between gap-2 border-b border-line px-4 py-3">
      <span className="inline-flex items-baseline gap-2.5">
        <h2 id="result-h" className="text-sm font-semibold">
          {title}
        </h2>
        <span className="text-xs text-ink-muted">
          {unavailable
            ? "history unavailable"
            : problem
              ? "no rows"
              : total === null
                ? ""
                : pluralize(total, "row")}
        </span>
        {spinning && (
          <Icon
            name="spinner"
            size={14}
            className="self-center text-ink-subtle motion-safe:animate-spin"
          />
        )}
      </span>
      <span className="inline-flex items-center gap-2">
        {following && (
          <LivePill tone="live">
            Live · read again every {LIVE_EVERY / 1000} s
          </LivePill>
        )}
        <Button
          type="button"
          variant="plain"
          size="small"
          onClick={() => copy(window.location.href)}
        >
          <Icon name="link" size={14} />
          {linkCopied ? "Link copied" : "Copy link"}
        </Button>
        <span role="status" className="sr-only">
          {linkCopied ? "Link copied" : ""}
        </span>
      </span>
    </div>
  );
};
