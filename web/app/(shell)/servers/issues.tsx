"use client";

import { useState } from "react";
import { isBehind } from "@/components/agents/versions";
import { Badge, TimeAgo } from "@/components/page";
import { Button, ButtonLink } from "@/components/ui/button";
import { Modal } from "@/components/ui/modal";
import type { components } from "@/lib/api/schema";

type Server = components["schemas"]["ServerSummary"];

type Issue = {
  key: string;
  badge: string;
  tone: "warn" | "info";
  title: React.ReactNode;
  meta: string;
};

// What is wrong with one server, if anything: its row shows a mark that
// opens these.
export const issuesOf = (s: Server, newest: string | null): Issue[] => [
  ...(s.stale
    ? [
        {
          key: "silent",
          badge: "Silent",
          tone: "warn" as const,
          title: (
            <>
              Has not reported for <TimeAgo time={s.last_seen_at} />
            </>
          ),
          meta: "Check it with systemctl status meridian-node."
        }
      ]
    : []),
  ...(isBehind(s.agent_version, newest)
    ? [
        {
          key: "behind",
          badge: "Behind",
          tone: "warn" as const,
          title: (
            <>
              Runs agent {s.agent_version}; the newest seen is {newest}
            </>
          ),
          meta: "It updates itself on its next report."
        }
      ]
    : []),
  ...(s.stray > 0
    ? [
        {
          key: "stray",
          badge: "Stray",
          tone: "info" as const,
          title: (
            <>
              Runs {s.stray} {s.stray === 1 ? "service" : "services"} Meridian
              did not place
            </>
          ),
          meta: "Remove it or leave it be."
        }
      ]
    : [])
];

// The dialog that lists what needs attention on one server.
export const IssuesModal = ({
  server,
  newest,
  onClose
}: {
  server: Server | undefined;
  newest: string | null;
  onClose: () => void;
}) => {
  // The server last shown stays while the dialog plays its way out.
  const [shown, setShown] = useState(server);
  if (server && server !== shown) setShown(server);
  const issues = shown ? issuesOf(shown, newest) : [];
  return (
    <Modal
      open={server != null && issues.length > 0}
      onClose={onClose}
      title={shown ? `${shown.short_name} needs attention` : ""}
    >
      <ul className="-mx-5 border-y border-line">
        {issues.map((a) => (
          <li
            key={a.key}
            className="flex items-start gap-3 border-b border-line px-5 py-3 last:border-b-0"
          >
            <Badge tone={a.tone}>{a.badge}</Badge>
            <div className="min-w-0 flex-1">
              <div>{a.title}</div>
              <div className="text-xs text-ink-muted">{a.meta}</div>
            </div>
          </li>
        ))}
      </ul>
      <div className="flex justify-end gap-2">
        <Button variant="plain" size="small" onClick={onClose}>
          Close
        </Button>
        {shown && (
          <ButtonLink
            href={`/servers/${shown.id}`}
            variant="primary"
            size="small"
            data-autofocus=""
          >
            Open server
          </ButtonLink>
        )}
      </div>
    </Modal>
  );
};
