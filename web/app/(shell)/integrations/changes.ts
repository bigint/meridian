import { field, Invalid } from "@/lib/api/action";
import { api, data, done } from "@/lib/api/client";

// The changes the Integrations page makes through the API. Secret values go
// to the API and nowhere else; the API never sends them back.

// setIntegration checks key's value with the service it is for and keeps it.
export async function setIntegration(
  key: string,
  form: FormData
): Promise<void> {
  const value = field(form, "value").trim();
  if (value === "") throw new Invalid({ value: ["can't be blank"] });
  await done(
    api.PUT("/api/integrations/{key}", {
      params: { path: { key } },
      body: { value }
    })
  );
}

// deleteIntegration forgets key, and returns what Cloudflare refused to
// delete.
export async function deleteIntegration(key: string): Promise<string[]> {
  const { left } = await data(
    api.DELETE("/api/integrations/{key}", { params: { path: { key } } })
  );
  return left;
}
