import { useQuery } from "@tanstack/react-query";
import { queries } from "@/lib/api/queries";
import type { Role } from "@/lib/api/types";

export const roles: Role[] = ["viewer", "member", "admin", "owner"];

// Until the session answers, nothing that changes anything shows.
export const useRole = (): Role => {
  const { data } = useQuery(queries.session());
  return data?.user.role ?? "viewer";
};

export const can = (role: Role, need: Role): boolean => {
  return roles.indexOf(role) >= roles.indexOf(need);
};

export const roleNames: Record<Role, string> = {
  viewer: "Viewer",
  member: "Member",
  admin: "Admin",
  owner: "Owner"
};

export const useCan = (need: Role): boolean => {
  return can(useRole(), need);
};
