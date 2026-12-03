import { field, Invalid } from "@/lib/api/action";
import { api, data, done } from "@/lib/api/client";

// The changes the Integrations pages make through the API. Keys go to the
// API and nowhere else; the API never sends them back.

// connectCloudflare checks the token against the zone and keeps both. A
// blank token keeps the one Meridian has.
export async function connectCloudflare(form: FormData): Promise<void> {
  const zone = field(form, "zone").trim();
  if (zone === "") throw new Invalid({ zone: ["can't be blank"] });
  await done(
    api.PUT("/api/cloudflare", {
      body: { api_token: field(form, "api_token").trim(), zone }
    })
  );
}

// disconnectCloudflare deletes the tunnels and records Meridian made, and
// returns what Cloudflare refused to delete.
export async function disconnectCloudflare(): Promise<string[]> {
  const { left } = await data(api.DELETE("/api/cloudflare"));
  return left;
}

// saveGitHubToken checks a personal access token with GitHub and keeps it.
export async function saveGitHubToken(form: FormData): Promise<void> {
  const token = field(form, "token").trim();
  if (token === "") throw new Invalid({ token: ["can't be blank"] });
  await done(api.PUT("/api/github/token", { body: { token } }));
}

// deleteGitHubToken forgets the token kept in settings.
export function deleteGitHubToken(): Promise<void> {
  return done(api.DELETE("/api/github/token"));
}
