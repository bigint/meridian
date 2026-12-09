import { Icon } from "@/components/icon";
import { chipClass } from "@/components/ui/chip";
import { clockSeconds, sameDay, shortDate } from "@/lib/time";
import type { useRuntimeLines } from "./use-runtime-lines";

const at = (s: number, withDate: boolean): string =>
  withDate
    ? `${shortDate(s * 1000)} ${clockSeconds(s * 1000)}`
    : clockSeconds(s * 1000);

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
  const { tail, from, to, ongoing } = lines;
  const withDate =
    !sameDay(from * 1000, Date.now()) || !sameDay(from * 1000, to * 1000);
  return (
    <div className="flex flex-wrap items-center gap-2">
      <span className="text-xs text-ink-muted">
        {"From "}
        <time
          className="font-mono text-ink"
          dateTime={new Date(from * 1000).toISOString()}
        >
          {at(from, withDate)}
        </time>
        {" to "}
        {ongoing ? (
          <span className="text-ink">now</span>
        ) : (
          <time
            className="font-mono text-ink"
            dateTime={new Date(to * 1000).toISOString()}
          >
            {at(to, withDate)}
          </time>
        )}
        {" UTC"}
      </span>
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
