import { coordinate, field } from "@/lib/api/action";
import { del, post, put } from "@/lib/api/client";
import type {
  CloudflareRemoved,
  CloudflareToken,
  EmailChannelInput,
  EmailTestSent,
  GitHubAppInput,
  HubLocationRequest,
  NotificationKind,
  RetentionInput,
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

export const saveRetention = (form: FormData): Promise<void> => {
  return put("/api/database/retention", {
    event_days: Number(field(form, "event_days")),
    metrics_days: Number(field(form, "metrics_days"))
  } satisfies RetentionInput);
};

export const deleteHistory = (): Promise<void> => {
  return del("/api/database/history");
};

// The password comes from its input, never mutation variables; the API never sends it back.
export const saveEmailChannel = (email: EmailChannelInput): Promise<void> => {
  return put("/api/notifications/email", email satisfies EmailChannelInput);
};

// Sends a test email to the signed-in user through these settings; keeps nothing.
export const testEmailChannel = (
  email: EmailChannelInput
): Promise<EmailTestSent> => {
  return post<EmailTestSent>(
    "/api/notifications/email/test",
    email satisfies EmailChannelInput
  );
};

export const removeChannel = (kind: NotificationKind): Promise<void> => {
  return del(`/api/notifications/${kind}`);
};
