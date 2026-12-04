"use client";

import { ConfirmButton } from "@/components/confirm-button";
import { AlertBox } from "@/components/page";
import {
  CardBody,
  SettingsCard,
  SettingsTab
} from "@/components/settings/layout";
import { useAction } from "@/lib/api/action";
import { removeServer } from "../../../changes";
import { useServer, useServerCrumbs } from "../../frame";

// A server's settings · Danger zone: taking it out of Meridian.
export const ServerDangerView = () => {
  const server = useServer();
  useServerCrumbs(
    { label: "Settings", href: `/servers/${server.id}/settings` },
    { label: "Danger zone" }
  );
  const remove = useAction({
    run: () => removeServer(server.id),
    done: () => ({
      notice: "Server removed. Its tokens no longer work.",
      to: "/servers"
    }),
    alert: true
  });
  return (
    <SettingsTab title="Danger zone">
      <SettingsCard id="remove" title="Remove server" danger>
        <CardBody>
          {server.roles.includes("control") && (
            <AlertBox tone="warn">
              <p>
                {server.short_name} runs Meridian itself (control role).
                Removing it takes Meridian&apos;s own server off the mesh.
              </p>
            </AlertBox>
          )}
          <div className="flex flex-wrap items-center justify-between gap-4">
            <div className="min-w-60 flex-1">
              <div className="font-medium">Remove {server.short_name}</div>
              <div className="text-xs text-ink-muted">
                Its tokens stop working and it leaves the mesh. Its history
                stays.
              </div>
            </div>
            <ConfirmButton
              message={`Remove ${server.name}? Its tokens stop working and it leaves the mesh. Its history stays.`}
              variant="danger"
              disabled={remove.isPending || remove.isSuccess}
              onConfirm={() => remove.mutate()}
            >
              Remove server
            </ConfirmButton>
          </div>
        </CardBody>
      </SettingsCard>
    </SettingsTab>
  );
};
