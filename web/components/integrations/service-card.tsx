"use client";

import { useState } from "react";
import { ConfirmButton } from "@/components/confirm-button";
import { Icon, type IconName } from "@/components/icon";
import { Badge } from "@/components/page";
import { Button } from "@/components/ui/button";
import { Card, CardBody, CardFooter, CardHeader } from "@/components/ui/card";
import { Facts } from "@/components/ui/facts";
import { KeyModal } from "./key-modal";
import {
  type Integration,
  look,
  removing,
  sourceName,
  useRemoveKey
} from "./keys";

// One service Meridian reaches with a key: what it is for, how the key is
// doing, and the two things to do with it. A key from the environment is
// changed there, so its card has no Set or Replace.
export const ServiceCard = ({
  it,
  name,
  purpose,
  icon,
  removeNote,
  canKeep,
  extra
}: {
  it: Integration;
  name: string;
  purpose: string;
  icon: IconName;
  removeNote: string;
  canKeep: boolean;
  // More rows for the Facts: the tunnel's.
  extra?: React.ReactNode;
}) => {
  const remove = useRemoveKey(it);
  const [editing, setEditing] = useState(false);
  const fromEnv = it.from === "environment";
  const { tone, icon: stateIcon } = look(it);
  return (
    <Card className="flex flex-col">
      <CardHeader
        title={
          <>
            <span
              className="inline-flex size-8 items-center justify-center rounded-lg bg-raised"
              aria-hidden="true"
            >
              <Icon name={icon} />
            </span>
            <span className="flex flex-col leading-tight">
              {name}
              <span className="text-xs font-normal text-ink-muted">
                {purpose}
              </span>
            </span>
          </>
        }
      >
        <Badge tone={tone}>
          <Icon name={stateIcon} />
          {it.status ?? (it.set ? "Set" : "Not connected")}
        </Badge>
      </CardHeader>
      <div className="flex-1">
        <CardBody>
          <Facts>
            <dt>Token</dt>
            <dd>
              {!it.set
                ? "Not set"
                : it.from === "environment"
                  ? "Set in the environment"
                  : "Set, sealed and never shown again"}
            </dd>
            {it.from && (
              <>
                <dt>Source</dt>
                <dd>
                  {it.from === "environment"
                    ? "The environment"
                    : "Stored in the database"}{" "}
                  <Badge mono>{sourceName(it.from)}</Badge>
                </dd>
              </>
            )}
            {extra}
            {it.problems.length > 0 && (
              <>
                <dt>Problems</dt>
                <dd className="flex flex-col gap-1 text-bad">
                  {it.problems.map((problem) => (
                    <span key={problem}>{problem}</span>
                  ))}
                </dd>
              </>
            )}
          </Facts>
        </CardBody>
      </div>
      <CardFooter>
        <div className="flex flex-wrap items-center gap-2">
          {!fromEnv && (
            <Button
              type="button"
              size="small"
              variant={it.set ? "default" : "primary"}
              disabled={!canKeep}
              aria-haspopup="dialog"
              onClick={() => setEditing(true)}
            >
              {it.set ? "Replace token" : "Set token"}
            </Button>
          )}
          {it.removable && (
            <ConfirmButton
              message={`Remove ${it.key}?`}
              detail={removing[it.key]}
              variant="danger"
              size="small"
              disabled={remove.isPending}
              onConfirm={() => remove.mutate()}
            >
              Remove
            </ConfirmButton>
          )}
          {fromEnv ? (
            <span>
              Set in the environment, so it can&apos;t be changed here.
            </span>
          ) : (
            it.removable && <span className="ms-auto">{removeNote}</span>
          )}
        </div>
      </CardFooter>
      {!fromEnv && (
        <KeyModal
          it={it}
          name={name}
          open={editing}
          onClose={() => setEditing(false)}
        />
      )}
    </Card>
  );
};
