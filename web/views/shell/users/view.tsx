import { useQuery } from "@tanstack/react-query";
import { useState } from "react";
import { ConfirmButton } from "@/components/confirm-button";
import { CopyButton } from "@/components/copy-button";
import { useCrumbs } from "@/components/crumbs";
import { FormProblems } from "@/components/form-errors";
import { Icon } from "@/components/icon";
import { PageHeader } from "@/components/page";
import { Pending } from "@/components/pending";
import { Alert } from "@/components/ui/alert";
import { Button } from "@/components/ui/button";
import { Card, CardHeader } from "@/components/ui/card";
import { Field } from "@/components/ui/field";
import { Modal } from "@/components/ui/modal";
import { EmptyRow, Table, TableWrap } from "@/components/ui/table";
import { field, onSubmit, problemsOf, useAction } from "@/lib/api/action";
import { queries } from "@/lib/api/queries";
import type { InviteRow, LinkSent, Role, UserRow } from "@/lib/api/types";
import { can, roleNames, roles, useRole } from "@/lib/role";
import { longTime } from "@/lib/time";
import {
  changeRole,
  inviteUser,
  removeUser,
  resetLink,
  revokeInvite
} from "./changes";

type Shown = {
  what: string;
  url: string;
  tone?: "ok" | "warn";
  note?: string;
};

// How a made link is shown: emailed, or for you to send, with why the email didn't go.
const shownLink = (
  { url, emailed, email_error }: LinkSent,
  said: { emailed: string; plain: string }
): Shown => {
  if (emailed) return { what: said.emailed, url };
  if (email_error)
    return {
      what: said.plain,
      url,
      tone: "warn",
      note: `The email didn't go: ${email_error}. Send them the link yourself.`
    };
  return { what: said.plain, url };
};

export const UsersView = () => {
  useCrumbs([{ label: "Users" }]);
  const users = useQuery(queries.users());
  const me = useRole();
  // A link is shown once, here, and gone when the page is left.
  const [shown, setShown] = useState<Shown | null>(null);
  return (
    <div className="flex flex-col gap-5">
      <PageHeader
        title="Users"
        meta={<span>Who can sign in, and what each of them may do.</span>}
      >
        {users.data && <InviteButton me={me} onLink={setShown} />}
      </PageHeader>
      {users.data ? (
        <>
          {shown && (
            <Alert
              tone={shown.tone ?? "ok"}
              title={shown.what}
              actions={<CopyButton text={shown.url} label="Copy link" />}
            >
              {shown.note && <p>{shown.note}</p>}
              <p>It works once and lasts 7 days. It is not shown again.</p>
              <code className="break-all text-xs">{shown.url}</code>
            </Alert>
          )}
          <UsersCard me={me} users={users.data.users} onLink={setShown} />
          <InvitesCard invites={users.data.invites} />
        </>
      ) : (
        <Pending queries={[users]} />
      )}
    </div>
  );
};

const roleChoices = (me: Role): Role[] => {
  return roles.filter((role) => role !== "owner" || me === "owner");
};

const InviteButton = ({
  me,
  onLink
}: {
  me: Role;
  onLink: (shown: Shown) => void;
}) => {
  const [open, setOpen] = useState(false);
  const [role, setRole] = useState<Role>("member");
  const invite = useAction({
    run: (input: { email: string; role: Role }) =>
      inviteUser(input.email, input.role)
  });
  const state = problemsOf(invite.error);
  const close = () => {
    setOpen(false);
    invite.reset();
  };
  return (
    <>
      <Button
        type="button"
        variant="primary"
        size="small"
        onClick={() => setOpen(true)}
      >
        Invite someone
      </Button>
      <Modal
        open={open}
        busy={invite.isPending}
        onClose={close}
        title="Invite someone"
        description="Emailed to them when email is set in Settings → Notifications; else send them the link. They choose their own password."
      >
        <form
          className="flex flex-col gap-4"
          onSubmit={onSubmit((fields, form) => {
            const email = field(fields, "email_address").trim();
            invite.mutate(
              { email, role },
              {
                onSuccess: (sent) => {
                  form.reset();
                  setOpen(false);
                  onLink(
                    shownLink(sent, {
                      emailed: `Invite emailed to ${email}`,
                      plain: "Invite link"
                    })
                  );
                }
              }
            );
          })}
        >
          <FormProblems
            error={invite.error}
            fields={["email_address", "role"]}
          />
          <Field label="Email" name="email_address" errors={state.errors}>
            <input
              type="email"
              name="email_address"
              id="email_address"
              required
              autoComplete="off"
              className="max-w-none"
              data-autofocus=""
            />
          </Field>
          <Field label="Role" name="role" errors={state.errors}>
            <select
              id="role"
              name="role"
              value={role}
              onChange={(e) => setRole(e.target.value as Role)}
            >
              {roleChoices(me).map((r) => (
                <option key={r} value={r}>
                  {roleNames[r]}
                </option>
              ))}
            </select>
          </Field>
          <div className="flex flex-wrap justify-end gap-2">
            <Button
              type="button"
              variant="plain"
              size="small"
              disabled={invite.isPending}
              onClick={() => setOpen(false)}
            >
              Cancel
            </Button>
            <Button
              type="submit"
              variant="primary"
              size="small"
              disabled={invite.isPending}
            >
              {invite.isPending && (
                <Icon name="spinner" className="motion-safe:animate-spin" />
              )}
              Make invite link
            </Button>
          </div>
        </form>
      </Modal>
    </>
  );
};

const UsersCard = ({
  me,
  users,
  onLink
}: {
  me: Role;
  users: UserRow[];
  onLink: (shown: Shown) => void;
}) => {
  return (
    <Card as="section" aria-labelledby="h-users" className="min-w-0">
      <CardHeader id="h-users" title="Users" />
      <TableWrap flush>
        <Table className="w-full">
          <thead>
            <tr>
              <th className="text-start">User</th>
              <th className="text-start">Role</th>
              <th className="text-start">Last seen (UTC)</th>
              <th>
                <span className="sr-only">Actions</span>
              </th>
            </tr>
          </thead>
          <tbody>
            {users.map((user) => (
              <UserLine key={user.id} me={me} user={user} onLink={onLink} />
            ))}
          </tbody>
        </Table>
      </TableWrap>
    </Card>
  );
};

const UserLine = ({
  me,
  user,
  onLink
}: {
  me: Role;
  user: UserRow;
  onLink: (shown: Shown) => void;
}) => {
  const role = useAction({
    run: (next: Role) => changeRole(user.id, next),
    done: () => ({ notice: "Role changed." }),
    alert: true
  });
  const remove = useAction({
    run: () => removeUser(user.id),
    done: () => ({ notice: `${user.display_name} removed.` }),
    alert: true
  });
  const reset = useAction({ run: () => resetLink(user.id), alert: true });
  // Nobody changes themselves, and only an Owner touches an Owner.
  const acts =
    !user.is_you && can(me, user.role === "owner" ? "owner" : "admin");
  return (
    <tr>
      <td>
        <div className="font-medium text-ink">
          {user.display_name}
          {user.is_you && (
            <span className="ms-2 text-xs font-normal text-ink-muted">you</span>
          )}
        </div>
        {user.name && (
          <div className="text-xs text-ink-muted">{user.email_address}</div>
        )}
      </td>
      <td>
        {acts ? (
          <select
            aria-label={`Role of ${user.display_name}`}
            value={user.role}
            disabled={role.isPending}
            onChange={(e) => role.mutate(e.target.value as Role)}
          >
            {roleChoices(me).map((r) => (
              <option key={r} value={r}>
                {roleNames[r]}
              </option>
            ))}
          </select>
        ) : (
          roleNames[user.role]
        )}
      </td>
      <td>{user.last_seen_at ? longTime(user.last_seen_at) : "Never"}</td>
      <td>
        {acts && (
          <div className="flex justify-end gap-2">
            <Button
              type="button"
              size="small"
              disabled={reset.isPending}
              onClick={() =>
                reset.mutate(undefined, {
                  onSuccess: (sent) =>
                    onLink(
                      shownLink(sent, {
                        emailed: `Reset link emailed to ${user.email_address}`,
                        plain: `Reset link for ${user.display_name}`
                      })
                    )
                })
              }
            >
              Reset link
            </Button>
            <ConfirmButton
              variant="danger"
              size="small"
              message={`Remove ${user.display_name}?`}
              detail="They are signed out now and can't sign in again."
              disabled={remove.isPending}
              onConfirm={() => remove.mutate()}
            >
              Remove
            </ConfirmButton>
          </div>
        )}
      </td>
    </tr>
  );
};

const InvitesCard = ({ invites }: { invites: InviteRow[] }) => {
  return (
    <Card as="section" aria-labelledby="h-invites" className="min-w-0">
      <CardHeader id="h-invites" title="Pending invites" />
      <TableWrap flush>
        <Table className="w-full">
          <thead>
            <tr>
              <th className="text-start">Email</th>
              <th className="text-start">Role</th>
              <th className="text-start">Invited by</th>
              <th className="text-start">Expires (UTC)</th>
              <th>
                <span className="sr-only">Actions</span>
              </th>
            </tr>
          </thead>
          <tbody>
            {invites.length === 0 && (
              <EmptyRow columns={5}>No pending invites.</EmptyRow>
            )}
            {invites.map((invite) => (
              <InviteLine key={invite.id} invite={invite} />
            ))}
          </tbody>
        </Table>
      </TableWrap>
    </Card>
  );
};

const InviteLine = ({ invite }: { invite: InviteRow }) => {
  const revoke = useAction({
    run: () => revokeInvite(invite.id),
    done: () => ({ notice: "Invite revoked." }),
    alert: true
  });
  return (
    <tr>
      <td className="font-medium text-ink">{invite.email_address}</td>
      <td>{roleNames[invite.role]}</td>
      <td>{invite.created_by ?? "Removed user"}</td>
      <td>{longTime(invite.expires_at)}</td>
      <td>
        <div className="flex justify-end">
          <Button
            type="button"
            size="small"
            variant="danger"
            disabled={revoke.isPending}
            onClick={() => revoke.mutate()}
          >
            Revoke
          </Button>
        </div>
      </td>
    </tr>
  );
};
