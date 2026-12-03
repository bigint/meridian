import { Icon } from "@/components/icon";
import { Badge } from "@/components/page";
import { cx } from "@/lib/cx";

// An accessory or connector on one host: running, stopped, not started, or unknown.
export function ConnectorState({ state }: { state: string }) {
  switch (state) {
    case "running":
      return <Badge tone="ok">running</Badge>;
    case "stopped":
      return <Badge tone="warn">stopped</Badge>;
    case "missing":
      return <Badge tone="bad">not started</Badge>;
    default:
      return (
        <Badge tooltip="No agent is reporting from this server">unknown</Badge>
      );
  }
}

// A walk-through: numbered steps joined by a line (app.css draws it), grouped
// by where you do them.
export function Walk({ children }: { children: React.ReactNode }) {
  return <ol className="flex flex-col">{children}</ol>;
}

// What a group of steps is called, and optionally where you do them.
export function Phase({
  as: Root = "h2",
  id,
  where,
  children
}: {
  as?: "h2" | "h3";
  id?: string;
  where?: React.ReactNode;
  children: React.ReactNode;
}) {
  return (
    <Root
      id={id}
      className="mb-3 text-xs font-semibold tracking-wider text-ink-muted uppercase not-first:mt-6"
    >
      {children}
      {where && " "}
      {where && (
        <span className="ms-1 font-mono font-normal tracking-normal text-ink-faint normal-case">
          {where}
        </span>
      )}
    </Root>
  );
}

// A step's prose, and a quieter note under it.
export function StepText({ children }: { children: React.ReactNode }) {
  return <p className="max-w-2xl text-ink-muted">{children}</p>;
}
export function StepNote({ children }: { children: React.ReactNode }) {
  return <p className="max-w-2xl text-xs text-ink-faint">{children}</p>;
}

// One step of a walk-through, ticked off when Meridian can see it done.
export function Step({
  number,
  title,
  done,
  children
}: {
  number: number;
  title: string;
  done: boolean;
  children: React.ReactNode;
}) {
  return (
    <li data-walk-step="" className="relative flex gap-4 pb-6 last:pb-0">
      <span
        className={cx(
          "grid size-7 shrink-0 place-items-center rounded-full border font-mono text-xs font-semibold icons:size-3.5",
          done
            ? "border-ok-line bg-ok-soft text-ok"
            : "border-line-strong bg-canvas text-ink-muted"
        )}
      >
        {done ? <Icon name="copied" /> : number}
      </span>
      <div className="flex min-w-0 flex-1 flex-col gap-2 pt-1">
        <h3 className="flex flex-wrap items-center gap-2 text-sm font-semibold text-ink">
          {title}
          {done && (
            <>
              {" "}
              <Badge tone="ok">Done</Badge>
            </>
          )}
        </h3>
        {children}
      </div>
    </li>
  );
}
