import { field, Invalid } from "@/lib/api/action";
import { api, data, done } from "@/lib/api/client";

// coordinate reads a number field: null when blank, NaN when not a number.
const coordinate = (value: string): number | null => {
  const text = value.trim();
  return text === "" ? null : Number(text);
};

// saveLocation saves where Meridian runs.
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
  await done(
    api.PUT("/api/settings/location", {
      body: {
        location_name: field(form, "location_name"),
        latitude,
        longitude
      }
    })
  );
};

// saveUser saves the signed-in person's name, email address and password
// (blank keeps the current one). A new email address or password needs the
// current password. The passwords go to the API and nowhere else: the caller
// reads them from their inputs, never from mutation variables.
export const saveUser = (user: {
  name: string;
  email_address: string;
  password: string;
  current_password: string;
}): Promise<void> => {
  return done(api.PUT("/api/settings/user", { body: user }));
};

// setIntegration checks key's value with the service it is for and keeps it.
// The value goes to the API and nowhere else, and the API never sends it
// back: the caller reads it from its input, never from mutation variables.
export const setIntegration = async (
  key: string,
  value: string
): Promise<void> => {
  if (value.trim() === "") throw new Invalid({ value: ["can't be blank"] });
  await done(
    api.PUT("/api/integrations/{key}", {
      params: { path: { key } },
      body: { value: value.trim() }
    })
  );
};

// deleteIntegration forgets key, and returns what Cloudflare refused to
// delete.
export const deleteIntegration = async (key: string): Promise<string[]> => {
  const { left } = await data(
    api.DELETE("/api/integrations/{key}", { params: { path: { key } } })
  );
  return left;
};

// startGitHubApp asks Meridian for the manifest that makes its GitHub App,
// then posts it to GitHub, which makes the App and sends the browser back to
// /settings/github/created with a code for it.
export const startGitHubApp = async (form: FormData): Promise<void> => {
  const org = field(form, "org").trim();
  const made = await data(
    api.POST("/api/github/manifest", {
      body: {
        org: org === "" ? null : org,
        webhook_url: field(form, "webhook_url").trim()
      }
    })
  );
  const post = document.createElement("form");
  post.method = "post";
  post.action = `${made.action}?state=${encodeURIComponent(made.state)}`;
  const manifest = document.createElement("input");
  manifest.type = "hidden";
  manifest.name = "manifest";
  manifest.value = made.manifest;
  post.append(manifest);
  document.body.append(post);
  post.submit();
};

// createGitHubApp turns the code GitHub sent back into the App, kept.
export const createGitHubApp = (code: string, state: string): Promise<void> => {
  return done(api.POST("/api/github/app", { body: { code, state } }));
};

// saveGitHubWebhook points the App's webhook at the address in the form.
export const saveGitHubWebhook = (form: FormData): Promise<void> => {
  return done(
    api.PUT("/api/github/app/webhook", {
      body: { webhook_url: field(form, "webhook_url").trim() }
    })
  );
};

// deleteGitHubApp forgets the App; it stays on GitHub until deleted there.
export const deleteGitHubApp = (): Promise<void> => {
  return done(api.DELETE("/api/github/app"));
};
