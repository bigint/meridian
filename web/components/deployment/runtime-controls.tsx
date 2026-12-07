import { Icon } from "@/components/icon";
import { chipClass } from "@/components/ui/chip";
import { Segmented, segmentClass } from "@/components/ui/segmented";
import { cx } from "@/lib/cx";
import { shortId } from "@/lib/uuid";
import { SPANS, type useRuntimeLines } from "./use-runtime-lines";

export const RuntimeControls = ({
  deploymentId,
  serviceName,
  lines,
  live,
  following
}: {
  deploymentId: string;
  serviceName: string;
  lines: ReturnType<typeof useRuntimeLines>;
  live: boolean;
  following: boolean;
}) => {
  const { span, tail } = lines;
  return (
    <div className="flex flex-wrap items-center gap-2">
      <span
        className={cx(chipClass(), "font-mono text-xs text-ink")}
        data-tooltip="Fixed to this deployment"
        // biome-ignore lint/a11y/noNoninteractiveTabindex: focus is how a keyboard reads the tooltip
        tabIndex={0}
      >
        <Icon name="logs" className="text-ink-subtle" />
        Deployment #{shortId(deploymentId)}
      </span>
      <Segmented role="group" aria-label="Time range">
        {SPANS.map(([value, label]) => (
          <button
            key={value}
            type="button"
            className={segmentClass()}
            aria-pressed={span === value}
            onClick={() => lines.pick(value)}
          >
            {label}
          </button>
        ))}
      </Segmented>
      {live && (
        <button
          type="button"
          className={cx(chipClass(true), "ms-auto")}
          aria-pressed={following}
          data-tooltip={`Live lines from every running container of ${serviceName}`}
          onClick={following ? tail.pause : tail.resume}
        >
          {following ? (
            <span className="size-2 rounded-full bg-ok" aria-hidden="true" />
          ) : (
            <Icon name="pause" />
          )}
          {following ? "Live" : "Paused"}
        </button>
      )}
    </div>
  );
};
