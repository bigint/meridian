import { field, Invalid } from "@/lib/api/action";
import { api, data, done } from "@/lib/api/client";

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

// Passwords come from the inputs, never mutation variables (React Query keeps those).
export const saveUser = (user: {
  name: string;
  email_address: string;
  password: string;
  current_password: string;
}): Promise<void> => {
  return done(api.PUT("/api/settings/user", { body: user }));
};

// The token comes from its input, never mutation variables; the API never sends it back.
export const saveCloudflareToken = async (value: string): Promise<void> => {
  if (value.trim() === "") throw new Invalid({ value: ["can't be blank"] });
  await done(
    api.PUT("/api/cloudflare/token", { body: { value: value.trim() } })
  );
};

export const deleteCloudflareToken = async (): Promise<string[]> => {
  const { left } = await data(api.DELETE("/api/cloudflare/token"));
  return left;
};

export const saveGitHubApp = (form: FormData): Promise<void> => {
  return done(
    api.PUT("/api/github/app", {
      body: {
        app_id: field(form, "app_id").trim(),
        private_key: field(form, "private_key")
      }
    })
  );
};

export const deleteGitHubApp = (): Promise<void> => {
  return done(api.DELETE("/api/github/app"));
};
