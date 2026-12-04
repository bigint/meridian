"use client";

import { ConfirmButton } from "@/components/confirm-button";
import { CardBody, SettingsCard } from "./layout";

// DangerCard is a settings page's card for the one change that cannot be
// taken back: what it does, and the button that asks before doing it.
// Anything above the line, a warning, comes as children.
export const DangerCard = ({
  id,
  title,
  what,
  detail,
  confirm,
  button,
  pending,
  onConfirm,
  children
}: {
  id: string;
  title: string;
  // The line's own heading, e.g. "Remove web-1".
  what: string;
  detail: React.ReactNode;
  // The question the button asks first.
  confirm: string;
  button: string;
  pending: boolean;
  onConfirm: () => void;
  children?: React.ReactNode;
}) => {
  return (
    <SettingsCard id={id} title={title} danger>
      <CardBody>
        {children}
        <div className="flex flex-wrap items-center justify-between gap-4">
          <div className="min-w-60 flex-1">
            <div className="font-medium">{what}</div>
            <div className="text-xs text-ink-muted">{detail}</div>
          </div>
          <ConfirmButton
            message={confirm}
            variant="danger"
            disabled={pending}
            onConfirm={onConfirm}
          >
            {button}
          </ConfirmButton>
        </div>
      </CardBody>
    </SettingsCard>
  );
};
