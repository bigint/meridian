import { field } from "@/lib/api/action";
import { api, data, done } from "@/lib/api/client";

// createToken makes an agent token: the token itself, which the API shows
// only once. Meridian keeps only its digest. kind is "server" (bound to the
// first server that uses it) or "fleet" (any new server joins with it).
export const createToken = (form: FormData) => {
  return data(
    api.POST("/api/agent-tokens", {
      body: {
        label: field(form, "label"),
        fleet: field(form, "kind") === "fleet"
      }
    })
  );
};

// revokeToken revokes token id; agents using it are refused from now on.
export const revokeToken = (id: number): Promise<void> => {
  return done(
    api.DELETE("/api/agent-tokens/{id}", { params: { path: { id } } })
  );
};
