import { field, Invalid } from "@/lib/api/action";
import { del, put } from "@/lib/api/client";
import type {
  CloudflareRemoved,
  CloudflareToken,
  GitHubAppInput,
  HubLocationRequest,
  UserSettingsRequest
} from "@/lib/api/types";

const coordinate = (value: string): number | null => {
  const text = value.trim();
  return text === "" ? null : Number(text);
};

export const saveLocation = async (form: FormData): Promise<void> => {
  const latitude = coordinate(field(form, "latitude"));
  const longitude = coordinate(field(form, "longitude"));
  const errors: Record<string, string[]> = {};
  if (latitude !== null && !Number.isFinite(latitude)) {
    errors.latitude = ["is not a number"];
  }
  if (longitude !== null && !Number.isFinite(longitude)) {
    errors.longitude = ["is not a number"];
  }
  if (Object.keys(errors).length > 0) throw new Invalid(errors);
  await put("/api/settings/location", {
    location_name: field(form, "location_name"),
    latitude,
    longitude
  } satisfies HubLocationRequest);
};

// Passwords come from the inputs, never mutation variables (React Query keeps those).
export const saveUser = (user: {
  name: string;
  email_address: string;
  password: string;
  current_password: string;
}): Promise<void> => {
  return put("/api/settings/user", user satisfies UserSettingsRequest);
};

// The token comes from its input, never mutation variables; the API never sends it back.
export const saveCloudflareToken = async (value: string): Promise<void> => {
  if (value.trim() === "") throw new Invalid({ value: ["can't be blank"] });
  await put("/api/cloudflare/token", {
    value: value.trim()
  } satisfies CloudflareToken);
};

export const deleteCloudflareToken = async (): Promise<string[]> => {
  const { left } = await del<CloudflareRemoved>("/api/cloudflare/token");
  return left;
};

export const saveGitHubApp = (form: FormData): Promise<void> => {
  return put("/api/github/app", {
    app_id: field(form, "app_id").trim(),
    private_key: field(form, "private_key")
  } satisfies GitHubAppInput);
};

export const deleteGitHubApp = (): Promise<void> => {
  return del("/api/github/app");
};
