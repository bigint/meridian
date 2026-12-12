import { CodeBlock } from "@/components/code-block";
import { Alert } from "@/components/ui/alert";
import { clockUtc, pad } from "@/lib/time";
import type { createJoinCommand } from "../changes";

export const JoinCommand = ({
  join,
  waited
}: {
  join: Awaited<ReturnType<typeof createJoinCommand>>;
  waited: number;
}) => {
  return (
    <>
      <p className="text-xs text-ink-muted">As root.</p>
      <CodeBlock code={join.command} label="Join command" />
      <p className="text-xs text-ink-muted">
        Servers reach one another over your Tailscale or NetBird network. Put
        the server on it and add <code>--private-address IP</code>, its address
        there, or its name there, such as a MagicDNS name; the installer prints
        the subnet to route to it. A second server joins only once every server
        has one, the first included.
      </p>
      <Alert
        tone="warn"
        live={false}
        title={`Works once, for an hour (until ${clockUtc(join.expires_at)}).`}
      >
        <p>
          Meridian can&apos;t show it again. After that, make a new command.
          Anyone with it can join a server, so share it only over a channel you
          trust.
        </p>
      </Alert>
      <div className="flex items-center gap-3 rounded-card border border-line bg-surface px-3.5 py-3">
        <span
          className="size-2 shrink-0 rounded-full bg-info"
          aria-hidden="true"
        />
        <div className="min-w-0 flex-1" role="status">
          <div className="font-medium">Waiting for the server to report…</div>
          <div className="text-xs text-ink-muted">
            This page moves to the new server as soon as its agent checks in.
          </div>
        </div>
        <span className="font-mono text-xs text-ink-muted" aria-hidden="true">
          waiting {Math.floor(waited / 60)}:{pad(waited % 60)}
        </span>
      </div>
    </>
  );
};
