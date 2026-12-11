import { field, Invalid } from "@/lib/api/action";
import { call, del, get, patch, post, put } from "@/lib/api/client";
import type {
  Created,
  DomainInput,
  DraftInput,
  RegistryCredentials,
  ServiceDetail,
  ServiceRegionsInput,
  ServiceRestart,
  ServiceSettings,
  Variables,
  VolumeInput
} from "@/lib/api/types";

type Settings = ServiceSettings;
type Policy = ServiceRestart["policy"];

// A section's form sends only its own fields, so saving one never undoes another's.
const sections = ["source", "build", "networking", "deploy"] as const;

export type Section = (typeof sections)[number];

const whole = (value: string): number => {
  const text = value.trim();
  return /^\d+$/.test(text) ? Number(text) : NaN;
};

const limit = (value: string): number => {
  return value.trim() === "" ? 0 : whole(value);
};

const millicores = (value: string): number => {
  const text = value.trim();
  if (text === "") return 0;
  return /^\d*\.?\d+$/.test(text) ? Math.round(Number(text) * 1000) : NaN;
};

const edited = (
  base: Settings,
  section: Section,
  form: FormData
): Settings | Record<string, string[]> => {
  const next: Settings = {
    ...base,
    source: { ...base.source },
    restart: { ...base.restart }
  };
  const text = (name: string): string | undefined =>
    form.has(name) ? field(form, name).trim() : undefined;
  switch (section) {
    case "source":
      if (next.source.kind === "image") {
        next.source.image = text("image") ?? next.source.image;
      } else {
        next.source.branch = text("branch") ?? next.source.branch;
        next.source.root_dir = text("root_dir") ?? next.source.root_dir;
        next.watch_paths =
          text("watch_paths")
            ?.split("\n")
            .map((line) => line.trim())
            .filter(Boolean) ?? next.watch_paths;
        // An unticked box isn't sent at all.
        next.auto_deploy = form.has("auto_deploy");
      }
      return next;
    case "build":
      next.source.dockerfile_path =
        text("dockerfile_path") ?? next.source.dockerfile_path;
      next.build_command = text("build_command") ?? next.build_command;
      next.start_command = text("start_command") ?? next.start_command;
      return next;
    case "networking": {
      const port = whole(field(form, "port"));
      if (Number.isNaN(port)) return { port: ["is not a number"] };
      next.port = port;
      return next;
    }
    case "deploy": {
      next.health_path = text("health_path") ?? next.health_path;
      next.restart.policy =
        (text("restart_policy") as Policy | undefined) ?? next.restart.policy;
      if (form.has("max_retries")) {
        const retries = whole(field(form, "max_retries"));
        if (Number.isNaN(retries)) return { max_retries: ["is not a number"] };
        next.restart.max_retries = retries;
      }
      if (form.has("health_timeout")) {
        const timeout = whole(field(form, "health_timeout"));
        if (Number.isNaN(timeout)) {
          return { health_timeout: ["is not a number"] };
        }
        next.health_timeout = timeout;
      }
      if (form.has("memory_mib")) {
        const memory = limit(field(form, "memory_mib"));
        if (Number.isNaN(memory)) return { memory_mib: ["is not a number"] };
        next.memory_mib = memory;
      }
      if (form.has("cpus")) {
        const cpu = millicores(field(form, "cpus"));
        if (Number.isNaN(cpu)) return { cpu_millicores: ["is not a number"] };
        next.cpu_millicores = cpu;
      }
      return next;
    }
  }
};

export const saveDraft = async (id: string, form: FormData): Promise<void> => {
  const raw = field(form, "section");
  const section = sections.find((s) => s === raw);
  if (!section) throw new Error(`No settings section ${raw}`);
  const current = await get<ServiceDetail>(`/api/services/${id}`);
  const settings = edited(current.draft ?? current.settings, section, form);
  if (!("source" in settings)) throw new Invalid(settings);
  await patch(`/api/services/${id}/draft`, {
    settings: settings as Settings
  } satisfies DraftInput);
};

export const discardDraft = (id: string): Promise<void> => {
  return del(`/api/services/${id}/draft`);
};

export const applyChanges = (id: string) => {
  return post<Created>(`/api/services/${id}/apply`);
};

export const redeploy = (id: string) => {
  return post<Created>(`/api/services/${id}/redeploy`);
};

export const deployLatest = async (id: string) => {
  const { data: deployment, status } = await call<Created>(
    "POST",
    `/api/services/${id}/deploy-latest`
  );
  return { deployment, started: status === 201 };
};

export const retryDeployment = (id: string) => {
  return post<Created>(`/api/deployments/${id}/retry`);
};

export const rollback = (id: string) => {
  return post<Created>(`/api/deployments/${id}/rollback`);
};

export const cancelDeployment = (id: string): Promise<void> => {
  return post(`/api/deployments/${id}/cancel`);
};

export const setServiceRegions = (
  id: string,
  form: FormData
): Promise<void> => {
  const regions = [...form.entries()].map(([region, count]) => ({
    region,
    count: limit(String(count))
  }));
  if (regions.some((w) => Number.isNaN(w.count))) {
    throw new Invalid({ regions: ["Counts are whole numbers."] });
  }
  return put(`/api/services/${id}/regions`, {
    regions: regions.filter((w) => w.count > 0)
  } satisfies ServiceRegionsInput);
};

export const resumeAutoDeploy = (id: string): Promise<void> => {
  return post(`/api/services/${id}/auto-deploy`);
};

export const saveVariables = (id: string, form: FormData): Promise<void> => {
  const names = form.getAll("name");
  const values = form.getAll("value");
  const vars: Record<string, string> = {};
  names.forEach((name, i) => {
    const value = values[i];
    if (typeof name !== "string" || name.trim() === "") return;
    vars[name.trim()] = typeof value === "string" ? value : "";
  });
  return put(`/api/services/${id}/variables`, { vars } satisfies Variables);
};

export const saveRegistry = async (id: string, form: FormData) => {
  const username = field(form, "username").trim();
  const password = field(form, "password");
  const missing: Record<string, string[]> = {};
  if (username === "") missing.username = ["is required"];
  if (password === "") missing.password = ["is required"];
  if (Object.keys(missing).length > 0) throw new Invalid(missing);
  await put(`/api/services/${id}/registry`, {
    username,
    password
  } satisfies RegistryCredentials);
};

export const removeRegistry = (id: string): Promise<void> => {
  return del(`/api/services/${id}/registry`);
};

// Answers the deployment it made, or nothing when there was nothing built to deploy it with.
export const attachVolume = (
  id: string,
  form: FormData
): Promise<Created | undefined> => {
  const region = field(form, "region");
  return put<Created | undefined>(`/api/services/${id}/volume`, {
    path: field(form, "path").trim(),
    region: region === "" ? undefined : region
  } satisfies VolumeInput);
};

export const removeVolume = (id: string): Promise<Created | undefined> => {
  return del<Created | undefined>(`/api/services/${id}/volume`);
};

export const deleteService = (id: string): Promise<void> => {
  return del(`/api/services/${id}`);
};

export const addDomain = async (id: string, form: FormData): Promise<void> => {
  const name = field(form, "name").trim();
  if (name === "") throw new Invalid({ name: ["can't be blank"] });
  await post(`/api/services/${id}/domains`, { name } satisfies DomainInput);
};

export const removeDomain = (id: string, name: string): Promise<void> => {
  return del(`/api/services/${id}/domains/${encodeURIComponent(name)}`);
};
