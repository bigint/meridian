import { del, post, put } from "@/lib/api/client";
import type {
  InviteRequest,
  LinkSent,
  Role,
  RoleRequest
} from "@/lib/api/types";

export const inviteUser = (
  email_address: string,
  role: Role
): Promise<LinkSent> => {
  return post<LinkSent>("/api/invites", {
    email_address,
    role
  } satisfies InviteRequest);
};

export const revokeInvite = (id: string): Promise<void> => {
  return del(`/api/invites/${id}`);
};

export const changeRole = (id: string, role: Role): Promise<void> => {
  return put(`/api/users/${id}/role`, { role } satisfies RoleRequest);
};

export const removeUser = (id: string): Promise<void> => {
  return del(`/api/users/${id}`);
};

export const resetLink = (id: string): Promise<LinkSent> => {
  return post<LinkSent>(`/api/users/${id}/reset-link`);
};
