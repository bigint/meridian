import { useQuery } from "@tanstack/react-query";
import { useState } from "react";
import { Link } from "@/components/link";
import { Pending } from "@/components/pending";
import { useProject, useProjectCrumbs } from "@/components/projects/frame";
import { SettingsTab } from "@/components/settings/layout";
import { Alert } from "@/components/ui/alert";
import { Card, CardBody, CardHeader } from "@/components/ui/card";
import { Toggle } from "@/components/ui/toggle";
import { useAction } from "@/lib/api/action";
import { queries } from "@/lib/api/queries";
import type { NotificationSwitches } from "@/lib/api/types";
import { useCan } from "@/lib/role";
import { setProjectNotifications } from "../../../../changes";

const kinds: {
  key: Exclude<keyof NotificationSwitches, "enabled">;
  name: string;
  detail: string;
}[] = [
  {
    key: "deploy_succeeded",
    name: "Deploy succeeded",
    detail: "A service in this project went live."
  },
  {
    key: "deploy_failed",
    name: "Deploy failed",
    detail: "A build or deploy failed, with its error."
  },
  {
    key: "domain_problem",
    name: "Domain or DNS problem",
    detail: "A domain got a new problem, such as a DNS record in the way."
  }
];

export const ProjectNotificationsView = () => {
  const project = useProject();
  useProjectCrumbs("Notifications");
  const notifications = useQuery(queries.projectNotifications(project.id));
  return (
    <SettingsTab title="Notifications">
      {notifications.data ? (
        <SwitchesCard
          id={project.id}
          name={project.name}
          saved={notifications.data.switches}
          emailSet={notifications.data.email_set}
        />
      ) : (
        <Pending queries={[notifications]} />
      )}
    </SettingsTab>
  );
};

const SwitchesCard = ({
  id,
  name,
  saved,
  emailSet
}: {
  id: string;
  name: string;
  saved: NotificationSwitches;
  emailSet: boolean;
}) => {
  const admin = useCan("admin");
  // Flipped at once; the server's answer follows.
  const [switches, setSwitches] = useState(saved);
  const save = useAction({
    run: (next: NotificationSwitches) => setProjectNotifications(id, next),
    alert: true
  });
  const flip = (next: NotificationSwitches) => {
    const before = switches;
    setSwitches(next);
    save.mutate(next, { onError: () => setSwitches(before) });
  };
  return (
    <Card
      as="section"
      id="notifications"
      aria-labelledby="h-notifications"
      className="min-w-0"
    >
      <CardHeader id="h-notifications" title="Email me" />
      <CardBody>
        <div className="flex flex-col gap-4">
          {!emailSet && (
            <Alert tone="warn">
              <p>
                Meridian can&apos;t send email yet, so nothing goes out.{" "}
                {admin ? (
                  <>
                    Set it in{" "}
                    <Link href="/settings/notifications">
                      Settings → Notifications
                    </Link>
                    .
                  </>
                ) : (
                  "Ask an admin to set it in Settings → Notifications."
                )}
              </p>
            </Alert>
          )}
          <Row
            name={`Notifications for ${name}`}
            detail="Your own switch: each user turns theirs on or off."
            on={switches.enabled}
            disabled={save.isPending}
            onChange={(enabled) => flip({ ...switches, enabled })}
          />
          <div className="flex flex-col gap-4 border-line border-t pt-4">
            {kinds.map((k) => (
              <Row
                key={k.key}
                name={k.name}
                detail={k.detail}
                on={switches.enabled && switches[k.key]}
                disabled={!switches.enabled || save.isPending}
                onChange={(on) => flip({ ...switches, [k.key]: on })}
              />
            ))}
          </div>
        </div>
      </CardBody>
    </Card>
  );
};

const Row = ({
  name,
  detail,
  on,
  disabled,
  onChange
}: {
  name: string;
  detail: string;
  on: boolean;
  disabled: boolean;
  onChange: (on: boolean) => void;
}) => {
  return (
    <div className="flex items-center justify-between gap-4">
      <div className="flex flex-col gap-0.5">
        <span className="text-sm text-ink">{name}</span>
        <span className="text-xs text-ink-muted">{detail}</span>
      </div>
      <Toggle on={on} label={name} disabled={disabled} onChange={onChange} />
    </div>
  );
};
