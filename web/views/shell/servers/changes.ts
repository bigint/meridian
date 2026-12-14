import { coordinate } from "@/lib/api/action";
import { del, post, put } from "@/lib/api/client";
import type {
  BuildsRequest,
  EdgeRequest,
  JoinRole,
  JoinTokenCreated,
  JoinTokenInput,
  LocationRequest,
  RegionRequest
} from "@/lib/api/types";

export const locateServer = (id: string, form: FormData): Promise<void> => {
  return put(`/api/servers/${id}/location`, {
    latitude: coordinate(form, "latitude"),
    longitude: coordinate(form, "longitude")
  } satisfies LocationRequest);
};

export const setServerRegion = (id: string, region: string): Promise<void> => {
  return put(`/api/servers/${id}/region`, {
    region
  } satisfies RegionRequest);
};

const optionalText = (form: FormData, name: string): string | null => {
  const value = String(form.get(name) ?? "").trim();
  return value === "" ? null : value;
};

export const setServerEdge = (id: string, form: FormData): Promise<void> => {
  return put(`/api/servers/${id}/edge`, {
    edge: form.get("edge") === "1",
    public_ipv4: optionalText(form, "public_ipv4"),
    public_ipv6: optionalText(form, "public_ipv6"),
    nameserver: form.get("nameserver") === "1"
  } satisfies EdgeRequest);
};

export const setServerBuilds = (id: string, form: FormData): Promise<void> => {
  return put(`/api/servers/${id}/builds`, {
    build_concurrency: Number(form.get("build_concurrency"))
  } satisfies BuildsRequest);
};

// No control role: that server is set up with install.sh, never from here.
export const createJoinCommand = (form: FormData) => {
  return post<JoinTokenCreated>("/api/join-tokens", {
    roles: form.getAll("role") as JoinRole[]
  } satisfies JoinTokenInput);
};

export const removeServer = (id: string): Promise<void> => {
  return del(`/api/servers/${id}`);
};
