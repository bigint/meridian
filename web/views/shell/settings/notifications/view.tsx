import { useQuery } from "@tanstack/react-query";
import { useState } from "react";
import { AutoRefresh } from "@/components/auto-refresh";
import { Icon } from "@/components/icon";
import { Title } from "@/components/integrations/parts";
import { Badge } from "@/components/page";
import { Pending } from "@/components/pending";
import { SettingsTab } from "@/components/settings/layout";
import { Button } from "@/components/ui/button";
import { Card, CardHeader } from "@/components/ui/card";
import { Modal } from "@/components/ui/modal";
import { queries } from "@/lib/api/queries";
import type { EmailChannel } from "@/lib/api/types";
import { EmailForm } from "./email-form";

const purpose = "Invites to new users, through your SMTP server";

const EmailRow = ({ email }: { email: EmailChannel | null }) => {
  const [open, setOpen] = useState(false);
  // How it's set, or null when it isn't.
  const summary = email
    ? `${email.host}:${email.port}, from ${email.from_address}`
    : null;
  const action = summary ? "Edit" : "Add";
  return (
    <li className="flex flex-wrap items-center gap-3 px-4 py-3">
      <span className="flex min-w-0 flex-1 items-center gap-3">
        <Title icon="mail" name="Email" purpose={summary ?? purpose} />
      </span>
      {summary ? (
        <Badge tone="ok">
          <Icon name="in_sync" />
          On
        </Badge>
      ) : (
        <Badge tone="mute">
          <Icon name="unknown" />
          Not set
        </Badge>
      )}
      <Button
        type="button"
        variant={summary ? "plain" : "primary"}
        size="small"
        onClick={() => setOpen(true)}
      >
        {action}
      </Button>
      <Modal
        open={open}
        onClose={() => setOpen(false)}
        title={`${action} email`}
        description={purpose}
      >
        <EmailForm email={email} onClose={() => setOpen(false)} />
      </Modal>
    </li>
  );
};

export const NotificationsView = () => {
  const read = useQuery(queries.notifications());
  return (
    <SettingsTab title="Notifications">
      <AutoRefresh topics={["settings"]} />
      {read.data ? (
        <Card as="section" aria-labelledby="h-notifications">
          <CardHeader id="h-notifications" title="Notifications" />
          <ul className="divide-y divide-line">
            <EmailRow email={read.data.email} />
          </ul>
        </Card>
      ) : (
        <Pending queries={[read]} />
      )}
    </SettingsTab>
  );
};
