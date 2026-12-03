"use client";

import { useQuery } from "@tanstack/react-query";
import { ConfirmButton } from "@/components/confirm-button";
import { Icon } from "@/components/icon";
import { Badge } from "@/components/page";
import { Pending } from "@/components/pending";
import { Button } from "@/components/ui/button";
import { Table } from "@/components/ui/table";
import { useAction } from "@/lib/api/action";
import { ApiError, isStatus } from "@/lib/api/client";
import { deleteSession } from "@/lib/api/observability";
import { queries } from "@/lib/api/queries";
import type { components } from "@/lib/api/schema";
import { setFlash } from "@/lib/flash";
import { pluralize } from "@/lib/text";
import { longTime } from "@/lib/time";
import { CardBody, CardFoot, SettingsCard } from "./layout";
import { dateOf, span } from "./time";
import { deviceOf } from "./user-agent";

type Session = components["schemas"]["SignedInSession"];

// A session's last_seen_at moves at most once an hour (auth.TouchEvery), so
// anything newer reads as this hour, not to the second.
const TOUCH_EVERY = 60 * 60 * 1000;

function LastActive({ session, now }: { session: Session; now: number }) {
  if (session.current) return <>Now</>;
  const seen = dateOf(session.last_seen_at);
  if (!seen) return <span className="text-ink-faint">—</span>;
  const gone = now - seen.getTime();
  return (
    <time dateTime={seen.toISOString()} data-tooltip={`${longTime(seen)} UTC`}>
      {gone < TOUCH_EVERY ? "Within the hour" : `${span(gone)} ago`}
    </time>
  );
}

// endSession signs one session out. A 404 means it had already ended
// (lapsed, or signed out elsewhere), which is what was asked for.
async function endSession(id: number): Promise<"ended" | "gone"> {
  try {
    await deleteSession(id);
    return "ended";
  } catch (error) {
    if (isStatus(error, 404)) return "gone";
    throw error;
  }
}

// reasonOf is why one sign-out failed, in the API's words when it has some.
function reasonOf(error: unknown): string {
  if (error instanceof ApiError && error.said) return error.said;
  return "Something went wrong.";
}

function SignOut({ session }: { session: Session }) {
  const out = useAction({
    run: () => endSession(session.id),
    done: (result) => ({
      notice:
        result === "gone"
          ? "That session had already ended."
          : "Signed that session out."
    }),
    alert: true
  });
  return (
    <Button
      type="button"
      size="small"
      disabled={out.isPending}
      onClick={() => out.mutate()}
    >
      <Icon name="sign_out" />
      Sign out
    </Button>
  );
}

// SessionsCard lists where the signed-in person is signed in, and signs
// out any of them but this one: that is the account menu's Sign out.
export function SessionsCard() {
  const read = useQuery(queries.sessions());
  const others = read.data?.sessions.filter((s) => !s.current) ?? [];
  // Tries every other session, counts one already gone as signed out, and
  // never stops at a failure: the list is refreshed afterwards either way
  // (run doesn't throw, so useAction always refreshes), and a partial
  // failure is an alert that says how many and why.
  const outAll = useAction({
    run: async () => {
      const total = others.length;
      const failures: string[] = [];
      for (const s of others) {
        try {
          await endSession(s.id);
        } catch (error) {
          failures.push(reasonOf(error));
        }
      }
      if (failures.length > 0) {
        const ended = total - failures.length;
        const why = [...new Set(failures)].join(" ");
        setFlash({
          alert: `Signed out ${ended} of ${pluralize(total, "other session")}. ${failures.length} failed: ${why}`
        });
      }
      return { total, failed: failures.length };
    },
    done: ({ total, failed }) =>
      failed > 0
        ? undefined
        : { notice: `Signed out ${pluralize(total, "other session")}.` },
    alert: true
  });
  const count = read.data?.sessions.length;
  const now = Date.now();
  return (
    <SettingsCard
      id="sessions"
      title={
        <>
          Sessions
          {count !== undefined && (
            <span className="font-normal text-ink-muted">
              · {count} signed in
            </span>
          )}
        </>
      }
      end={
        <ConfirmButton
          message={`Sign out ${pluralize(others.length, "other session")}? This device stays signed in.`}
          variant="danger"
          size="small"
          disabled={others.length === 0 || outAll.isPending}
          onConfirm={() => outAll.mutate()}
        >
          Sign out everywhere else
        </ConfirmButton>
      }
    >
      {read.data ? (
        <div className="relative overflow-x-auto">
          <Table className="w-full">
            <thead>
              <tr>
                <th className="text-start">Device</th>
                <th className="text-start">IP</th>
                <th className="text-start">Last active</th>
                <th className="text-end">
                  <span className="sr-only">Action</span>
                </th>
              </tr>
            </thead>
            <tbody>
              {read.data.sessions.map((s) => {
                const d = deviceOf(s.user_agent);
                return (
                  <tr key={s.id}>
                    <td>
                      <div className="flex items-center gap-2.5">
                        <Icon name={d.kind} className="text-ink-muted" />
                        <div className="min-w-0">
                          <div className="font-medium text-ink">{d.device}</div>
                          <div
                            className="truncate text-xs"
                            data-tooltip={s.user_agent ?? undefined}
                          >
                            {d.browser}
                          </div>
                        </div>
                      </div>
                    </td>
                    <td className="font-mono text-xs text-ink">
                      {s.ip ?? <span className="text-ink-faint">—</span>}
                    </td>
                    <td className="text-ink">
                      <LastActive session={s} now={now} />
                    </td>
                    <td className="text-end">
                      {s.current ? (
                        <Badge
                          tone="ok"
                          tooltip="Sign this device out from the account menu."
                        >
                          <Icon name="check" />
                          This device
                        </Badge>
                      ) : (
                        <SignOut session={s} />
                      )}
                    </td>
                  </tr>
                );
              })}
            </tbody>
          </Table>
        </div>
      ) : (
        <CardBody>
          <Pending queries={[read]} />
        </CardBody>
      )}
      <CardFoot>
        Sessions end 14 days after they were last used, and 90 days after they
        began. This device signs out from the account menu.
      </CardFoot>
    </SettingsCard>
  );
}
