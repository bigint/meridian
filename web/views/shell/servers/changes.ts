import { field, Invalid } from "@/lib/api/action";
import { api, data, done } from "@/lib/api/client";

// The changes the Servers pages make through the API.

// coordinate reads a latitude or longitude field: null when blank, NaN when
// it is not a number.
const coordinate = (value: string): number | null => {
  const text = value.trim();
  if (text === "") return null;
  const number = Number(text);
  return Number.isFinite(number) ? number : NaN;
};

// locateServer places server id on the map; blank fields take it off.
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
  await done(
    api.PUT("/api/servers/{id}/location", {
      params: { path: { id } },
      body: { latitude, longitude }
    })
  );
};

// The roles a server added here may have. The control server runs Meridian
// itself and is set up on its host with install.sh, never from this page.
type Role = "builder" | "node";
const roleNames: Role[] = ["builder", "node"];

// createJoinCommand makes a one-time join token for the ticked roles: the
// command that installs and joins a server with it, which the API shows only
// once.
export const createJoinCommand = async (form: FormData) => {
  const roles = form
    .getAll("role")
    .filter((r): r is Role => roleNames.includes(r as Role));
  if (roles.length === 0) {
    throw new Invalid({ roles: ["pick at least one role"] });
  }
  return data(api.POST("/api/join-tokens", { body: { roles } }));
};

// removeServer takes server id out: its tokens stop working and it gives
// up its subnet.
export const removeServer = (id: string): Promise<void> => {
  return done(api.DELETE("/api/servers/{id}", { params: { path: { id } } }));
};
