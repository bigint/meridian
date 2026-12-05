"use client";

import { DangerCard } from "@/components/settings/danger-card";
import { SettingsTab } from "@/components/settings/layout";
import { Alert } from "@/components/ui/alert";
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
      <DangerCard
        id="remove"
        title="Remove server"
        what={`Remove ${server.name}`}
        detail="Its tokens stop working and it gives up its subnet. Its history stays."
        confirm={`Remove ${server.name}?`}
        confirmDetail="Its tokens stop working and it gives up its subnet. Its history stays. This can't be undone."
        typeToConfirm={server.name}
        button="Remove server"
        pending={remove.isPending || remove.isSuccess}
        onConfirm={() => remove.mutate()}
      >
        {server.roles.includes("control") && (
          <Alert tone="warn">
            <p>
              {server.name} runs Meridian itself (control role). Removing it
              takes Meridian&apos;s own server out of Meridian.
            </p>
          </Alert>
        )}
      </DangerCard>
    </SettingsTab>
  );
};
