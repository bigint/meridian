"use client";

import { ConfirmButton } from "@/components/confirm-button";
import { Icon, type IconName } from "@/components/icon";
import { Badge } from "@/components/page";
import { Button } from "@/components/ui/button";
import { Card, CardBody, CardFooter, CardHeader } from "@/components/ui/card";
import { Facts } from "@/components/ui/facts";
import {
  type Integration,
  inputId,
  look,
  removing,
  sourceName,
  useRemoveKey
} from "./keys";

// One service Meridian reaches with a key: what it is for, how the key is
// doing, and the two things to do with it.
export function ServiceCard({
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
}) {
  const remove = useRemoveKey(it);
  const { tone, icon: stateIcon } = look(it);
  return (
    <Card className="flex flex-col">
      <CardHeader>
        <span className="flex items-center gap-2.5">
          <span className="inline-flex size-8 items-center justify-center rounded-lg bg-raised">
            <Icon name={icon} />
          </span>
          <span className="flex flex-col leading-tight">
            {name}
            <span className="text-xs font-normal text-ink-muted">
              {purpose}
            </span>
          </span>
        </span>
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
          <Button
            type="button"
            size="small"
            disabled={!canKeep || it.from === "environment"}
            onClick={() => document.getElementById(inputId(it.key))?.focus()}
          >
            {it.set ? "Replace token" : "Add token"}
          </Button>
          {it.removable && (
            <ConfirmButton
              message={removing[it.key] ?? `Remove ${it.key}?`}
              variant="danger"
              size="small"
              disabled={remove.isPending}
              onConfirm={() => remove.mutate()}
            >
              Remove
            </ConfirmButton>
          )}
          {it.removable && <span className="ms-auto">{removeNote}</span>}
        </div>
      </CardFooter>
    </Card>
  );
}
