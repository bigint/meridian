"use client";

import Link from "next/link";
import { useState } from "react";
import { isBehind } from "@/components/agents/versions";
import { CodeBlock } from "@/components/code-block";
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
  meta: React.ReactNode;
  command?: { code: string; label: string };
};

// How a server that is behind moves to a release. One set up by install.sh
// has roles: that release's installer with those roles moves it, and it
// keeps its identity and the images it was installed from. One with no
// roles is an agent run by hand with docker; install.sh would make it a
// full install, so it is run again with the release's image instead, which
// the line under Agents uses. Its token was shown once and Meridian keeps
// only a digest, so the container's environment is likely its only copy:
// it is read before the container goes.
const upgradeOf = (
  s: Server,
  release: string
): Pick<Issue, "meta" | "command"> =>
  s.roles.length > 0
    ? {
        meta: "Servers don't update themselves. Run this on the server as root to move it to Meridian's release.",
        command: {
          code: `curl -fsSL https://github.com/bigint/meridian/releases/download/${release}/install.sh | sh -s -- --role ${s.roles.join(",")} --version ${release}`,
          label: "Upgrade command"
        }
      }
    : {
        meta: (
          <>
            Servers don't update themselves. On the server, print the agent's
            token with this first: it is likely the only copy. Then run{" "}
            <code>docker rm -f meridian-agent</code> and the line under{" "}
            <Link href="/agents">Agents, Connect an agent</Link> with that
            token: it runs the <code>meridian-node:{release}</code> image.
          </>
        ),
        command: {
          code: "docker inspect -f '{{range .Config.Env}}{{println .}}{{end}}' meridian-agent | grep '^MERIDIAN_TOKEN='",
          label: "Print the agent's token"
        }
      };

// What is wrong with one server, if anything: its row shows a mark that
// opens these. release is the one every server should run.
export const issuesOf = (s: Server, release: string | null): Issue[] => [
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
  ...(release && isBehind(s.agent_version, release)
    ? [
        {
          key: "behind",
          badge: "Behind",
          tone: "warn" as const,
          title: (
            <>
              Runs {s.agent_version}; Meridian runs {release}
            </>
          ),
          ...upgradeOf(s, release)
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
  release,
  onClose
}: {
  server: Server | undefined;
  release: string | null;
  onClose: () => void;
}) => {
  // The server last shown stays while the dialog plays its way out.
  const [shown, setShown] = useState(server);
  if (server && server !== shown) setShown(server);
  const issues = shown ? issuesOf(shown, release) : [];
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
              {a.command && (
                <div className="mt-2">
                  <CodeBlock code={a.command.code} label={a.command.label} />
                </div>
              )}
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
