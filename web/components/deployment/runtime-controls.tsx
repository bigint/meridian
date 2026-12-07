import { Icon } from "@/components/icon";
import { chipClass } from "@/components/ui/chip";
import { Segmented, segmentClass } from "@/components/ui/segmented";
import { SPANS, type useRuntimeLines } from "./use-runtime-lines";

export const RuntimeControls = ({
  serviceName,
  lines,
  live,
  following,
  actions
}: {
  serviceName: string;
  lines: ReturnType<typeof useRuntimeLines>;
  live: boolean;
  following: boolean;
  actions: React.ReactNode;
}) => {
  const { span, tail } = lines;
  return (
    <div className="flex flex-wrap items-center gap-2">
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
          className={chipClass(true)}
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
      {actions}
    </div>
  );
};
