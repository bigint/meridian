import { coordinate, field } from "@/lib/api/action";
import { del, put } from "@/lib/api/client";
import type {
  CloudflareRemoved,
  CloudflareToken,
  GitHubAppInput,
  HubLocationRequest,
  UserSettingsRequest
} from "@/lib/api/types";

export const saveLocation = (form: FormData): Promise<void> => {
  return put("/api/settings/location", {
    location_name: field(form, "location_name"),
    latitude: coordinate(form, "latitude"),
    longitude: coordinate(form, "longitude")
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
export const saveCloudflareToken = (value: string): Promise<void> => {
  return put("/api/cloudflare/token", { value } satisfies CloudflareToken);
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
