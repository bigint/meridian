import { useQuery } from "@tanstack/react-query";
import { useState } from "react";
import { AutoRefresh } from "@/components/auto-refresh";
import { useCrumbs } from "@/components/crumbs";
import { Icon, type IconName } from "@/components/icon";
import { Title } from "@/components/integrations/parts";
import { Badge } from "@/components/page";
import { Pending } from "@/components/pending";
import { SettingsTab } from "@/components/settings/layout";
import { Button } from "@/components/ui/button";
import { Card, CardHeader } from "@/components/ui/card";
import { Modal } from "@/components/ui/modal";
import { queries } from "@/lib/api/queries";
import type { NotificationKind, Notifications } from "@/lib/api/types";
import { EmailForm } from "./email-form";

type ChannelInfo = {
  kind: NotificationKind;
  name: string;
  icon: IconName;
  purpose: string;
  // How it's set, or null when it isn't.
  summary: string | null;
  form: (close: () => void) => React.ReactNode;
};

// Every kind of channel, in the order shown. A new kind adds its entry and its form.
const channels = (set: Notifications): ChannelInfo[] => {
  return [
    {
      kind: "email",
      name: "Email",
      icon: "mail",
      purpose: "Invites to new users, through your SMTP server",
      summary: set.email
        ? `${set.email.host}:${set.email.port}, from ${set.email.from_address}`
        : null,
      form: (close) => <EmailForm email={set.email} onClose={close} />
    }
  ];
};

const ChannelRow = ({ channel }: { channel: ChannelInfo }) => {
  const [open, setOpen] = useState(false);
  const action = channel.summary ? "Edit" : "Add";
  return (
    <li className="flex flex-wrap items-center gap-3 px-4 py-3">
      <span className="flex min-w-0 flex-1 items-center gap-3">
        <Title
          icon={channel.icon}
          name={channel.name}
          purpose={channel.summary ?? channel.purpose}
        />
      </span>
      {channel.summary ? (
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
        variant={channel.summary ? "plain" : "primary"}
        size="small"
        onClick={() => setOpen(true)}
      >
        {action}
      </Button>
      <Modal
        open={open}
        onClose={() => setOpen(false)}
        title={`${action} ${channel.name.toLowerCase()}`}
        description={channel.purpose}
      >
        {open && channel.form(() => setOpen(false))}
      </Modal>
    </li>
  );
};

export const NotificationsView = () => {
  useCrumbs([{ label: "Settings", href: "/settings" }]);
  const read = useQuery(queries.notifications());
  return (
    <SettingsTab title="Notifications">
      <AutoRefresh topics={["settings"]} />
      {read.data ? (
        <Card as="section" aria-labelledby="h-notifications">
          <CardHeader id="h-notifications" title="Notifications" />
          <ul className="divide-y divide-line">
            {channels(read.data).map((channel) => (
              <ChannelRow key={channel.kind} channel={channel} />
            ))}
          </ul>
        </Card>
      ) : (
        <Pending queries={[read]} />
      )}
    </SettingsTab>
  );
};
