import { field, Invalid } from "@/lib/api/action";
import { del, post, put } from "@/lib/api/client";
import type {
  BuildsRequest,
  EdgeRequest,
  JoinTokenCreated,
  JoinTokenInput,
  LocationRequest,
  RegionRequest
} from "@/lib/api/types";

const coordinate = (value: string): number | null => {
  const text = value.trim();
  if (text === "") return null;
  const number = Number(text);
  return Number.isFinite(number) ? number : NaN;
};

export const locateServer = async (
  id: string,
  form: FormData
): Promise<void> => {
  const latitude = coordinate(field(form, "latitude"));
  const longitude = coordinate(field(form, "longitude"));
  const errors: Record<string, string[]> = {};
  if (Number.isNaN(latitude)) errors.latitude = ["is not a number"];
  if (Number.isNaN(longitude)) errors.longitude = ["is not a number"];
  if (Object.keys(errors).length > 0) throw new Invalid(errors);
  await put(`/api/servers/${id}/location`, {
    latitude,
    longitude
  } satisfies LocationRequest);
};

export const setServerRegion = (id: string, region: string): Promise<void> => {
  return put(`/api/servers/${id}/region`, {
    region
  } satisfies RegionRequest);
};

export const setServerEdge = (id: string, form: FormData): Promise<void> => {
  return put(`/api/servers/${id}/edge`, {
    edge: form.get("edge") === "1"
  } satisfies EdgeRequest);
};

export const setServerBuilds = (id: string, form: FormData): Promise<void> => {
  return put(`/api/servers/${id}/builds`, {
    build_concurrency: Number(form.get("build_concurrency"))
  } satisfies BuildsRequest);
};

// No control role: that server is set up with install.sh, never from here.
type Role = "builder" | "node";
const roleNames: Role[] = ["builder", "node"];

export const createJoinCommand = async (form: FormData) => {
  const roles = form
    .getAll("role")
    .filter((r): r is Role => roleNames.includes(r as Role));
  if (roles.length === 0) {
    throw new Invalid({ roles: ["pick at least one role"] });
  }
  return post<JoinTokenCreated>("/api/join-tokens", {
    roles
  } satisfies JoinTokenInput);
};

export const removeServer = (id: string): Promise<void> => {
  return del(`/api/servers/${id}`);
};
