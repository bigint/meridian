import type { RefObject } from "react";
import {
  deleteIntegration,
  setIntegration
} from "@/app/(shell)/settings/changes";
import type { IconName } from "@/components/icon";
import type { Tone } from "@/components/ui/tone";
import { useAction } from "@/lib/api/action";
import type { components } from "@/lib/api/schema";

export type Integration = components["schemas"]["Integration"];

// What each key is, in a few words.
export const what: Record<string, string> = {
  GITHUB_PAT: "GitHub personal access token",
  CLOUDFLARE_API_TOKEN: "Cloudflare API token"
};

// What a key unlocks, by key: the modal's description.
export const unlocks: Record<string, string> = {
  GITHUB_PAT:
    "Lets Meridian list your repositories, build them, and deploy on a push.",
  CLOUDFLARE_API_TOKEN:
    "Lets Meridian make the shared tunnel and keep a DNS record for every domain you add to a service."
};

// What an empty value looks like, by key.
export const examples: Record<string, string> = {
  GITHUB_PAT: "github_pat_…",
  CLOUDFLARE_API_TOKEN: "Cloudflare API token"
};

// What removing a key does, by key.
export const removing: Record<string, string> = {
  GITHUB_PAT:
    "Remove GITHUB_PAT? Meridian can't read repositories until it is set again, unless GITHUB_PAT is set in the environment.",
  CLOUDFLARE_API_TOKEN:
    "Remove CLOUDFLARE_API_TOKEN? Meridian deletes the tunnel and DNS records it made, and services lose their domains."
};

// The tone and icon a key's state wears. A key that isn't set is quiet.
export const look = (it: Integration): { tone: Tone; icon: IconName } => {
  if (it.tone === "ok") return { tone: "ok", icon: "in_sync" };
  if (it.tone === "warn") return { tone: "warn", icon: "warn" };
  if (it.tone === "bad") return { tone: "bad", icon: "bad" };
  return { tone: "mute", icon: "unknown" };
};

export const sourceName = (from: Integration["from"]): string => {
  return from === "environment" ? "env" : "database";
};

// useSaveKey saves the key typed into input. The value never rides in the
// mutation's variables (React Query keeps those): run reads it from the
// input and empties the input once the answer is in, success or not.
export const useSaveKey = (
  it: Integration,
  input: RefObject<HTMLInputElement | null>
) => {
  return useAction({
    run: async () => {
      const field = input.current;
      try {
        await setIntegration(it.key, field?.value ?? "");
      } finally {
        if (field) field.value = "";
      }
    },
    done: () => ({ notice: `${it.key} saved.` })
  });
};

export const useRemoveKey = (it: Integration) => {
  return useAction({
    run: () => deleteIntegration(it.key),
    alert: true,
    done: (left) => ({
      notice:
        left.length === 0
          ? `${it.key} removed.`
          : `${it.key} removed. Delete these in Cloudflare yourself: ${left.join("; ")}.`
    })
  });
};
