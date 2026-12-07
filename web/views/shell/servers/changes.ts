import { field, Invalid } from "@/lib/api/action";
import { api, data, done } from "@/lib/api/client";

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
  await done(
    api.PUT("/api/servers/{id}/location", {
      params: { path: { id } },
      body: { latitude, longitude }
    })
  );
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
  return data(api.POST("/api/join-tokens", { body: { roles } }));
};

export const removeServer = (id: string): Promise<void> => {
  return done(api.DELETE("/api/servers/{id}", { params: { path: { id } } }));
};
