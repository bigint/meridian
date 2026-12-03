import { field, Invalid } from "@/lib/api/action";
import { api, done } from "@/lib/api/client";

// coordinate reads a number field: null when blank, NaN when not a number.
function coordinate(value: string): number | null {
  const text = value.trim();
  return text === "" ? null : Number(text);
}

// saveAccount saves where Meridian runs.
export async function saveAccount(form: FormData): Promise<void> {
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
    api.PUT("/api/settings/account", {
      body: {
        location_name: field(form, "location_name"),
        latitude,
        longitude
      }
    })
  );
}

// saveUser saves the signed-in person's name, email address and password.
// The password goes to the API and nowhere else.
export function saveUser(form: FormData): Promise<void> {
  return done(
    api.PUT("/api/settings/user", {
      body: {
        name: field(form, "name"),
        email_address: field(form, "email_address"),
        password: field(form, "password")
      }
    })
  );
}
