"use client";

import { useEffect, useRef, useState } from "react";
import { LivePill } from "@/components/ui/live-pill";
import { useLive } from "@/lib/use-live";

// A build's log: what Meridian kept when the page loaded, then each new
// piece from /live as the builder sends it. building says whether more can
// come; once it can't, the stream closes.
export function BuildLog({
  deploymentId,
  log,
  building
}: {
  deploymentId: number;
  log: string;
  building: boolean;
}) {
  return building ? (
    <LiveLog deploymentId={deploymentId} log={log} />
  ) : (
    <Log text={log} />
  );
}

function LiveLog({ deploymentId, log }: { deploymentId: number; log: string }) {
  // The text as it was when the stream opened; a refresh of the page
  // mustn't add it twice.
  const [start] = useState(log);
  const [more, setMore] = useState("");
  const status = useLive(
    { stream: "build", deployment_id: deploymentId },
    (data, type) => {
      if (type === "build" && typeof data === "string") {
        setMore((text) => text + data);
      }
    }
  );
  return (
    <div className="flex flex-col gap-2">
      <div>
        {status === "connected" ? (
          <LivePill tone="live">Live</LivePill>
        ) : status === "rejected" ? (
          <LivePill tone="stopped">Stopped: reload to try again</LivePill>
        ) : (
          <LivePill tone="quiet">Connecting…</LivePill>
        )}
      </div>
      <Log text={start + more} follow />
    </div>
  );
}

function Log({ text, follow = false }: { text: string; follow?: boolean }) {
  const end = useRef<HTMLPreElement>(null);
  // biome-ignore lint/correctness/useExhaustiveDependencies: new text is what scrolls the log to its end
  useEffect(() => {
    if (follow) end.current?.scrollTo({ top: end.current.scrollHeight });
  }, [text, follow]);
  if (!text) return <p className="text-ink-muted">Nothing logged yet.</p>;
  return (
    <pre
      ref={end}
      role="log"
      aria-label="Build log"
      className="max-h-svh overflow-auto rounded-md border border-line bg-surface px-3 py-2 font-mono text-xs wrap-anywhere whitespace-pre-wrap"
    >
      {text}
    </pre>
  );
}
