import { field } from "@/lib/api/action";
import { call, del, get, patch, post, put } from "@/lib/api/client";
import type {
  Created,
  DomainInput,
  DraftInput,
  RegistryCredentials,
  ServiceDetail,
  ServiceNodesInput,
  ServiceProjectInput,
  ServiceRestart,
  ServiceSettings,
  Variables,
  VolumeInput
} from "@/lib/api/types";

type Policy = ServiceRestart["policy"];

// A section's form sends only its own fields, so saving one never undoes another's.
export type Section = "source" | "build" | "networking" | "deploy";

const edited = (
  base: ServiceSettings,
  section: Section,
  form: FormData
): ServiceSettings => {
  const next: ServiceSettings = {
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
    case "networking":
      next.port = Number(field(form, "port"));
      return next;
    case "deploy":
      next.health_path = text("health_path") ?? next.health_path;
      next.restart.policy =
        (text("restart_policy") as Policy | undefined) ?? next.restart.policy;
      if (form.has("max_retries")) {
        next.restart.max_retries = Number(field(form, "max_retries"));
      }
      if (form.has("health_timeout")) {
        next.health_timeout = Number(field(form, "health_timeout"));
      }
      if (form.has("memory_mib")) {
        next.memory_mib = Number(field(form, "memory_mib"));
      }
      if (form.has("cpus")) {
        next.cpu_millicores = Math.round(Number(field(form, "cpus")) * 1000);
      }
      return next;
  }
};

export const saveDraft = async (id: string, form: FormData): Promise<void> => {
  const section = field(form, "section") as Section;
  const current = await get<ServiceDetail>(`/api/services/${id}`);
  await patch(`/api/services/${id}/draft`, {
    settings: edited(current.draft ?? current.settings, section, form)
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

export const setServiceNodes = (id: string, form: FormData): Promise<void> => {
  return put(`/api/services/${id}/nodes`, {
    node_ids: form.getAll("node").map(String)
  } satisfies ServiceNodesInput);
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
  await put(`/api/services/${id}/registry`, {
    username: field(form, "username").trim(),
    password: field(form, "password")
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
  const node = field(form, "node");
  return put<Created | undefined>(`/api/services/${id}/volume`, {
    path: field(form, "path").trim(),
    node_id: node === "" ? undefined : node
  } satisfies VolumeInput);
};

export const removeVolume = (id: string): Promise<Created | undefined> => {
  return del<Created | undefined>(`/api/services/${id}/volume`);
};

export const moveService = (id: string, projectId: string): Promise<void> => {
  return put(`/api/services/${id}/project`, {
    project_id: projectId
  } satisfies ServiceProjectInput);
};

export const deleteService = (id: string): Promise<void> => {
  return del(`/api/services/${id}`);
};

export const addDomain = async (id: string, form: FormData): Promise<void> => {
  await post(`/api/services/${id}/domains`, {
    name: field(form, "name").trim()
  } satisfies DomainInput);
};

export const removeDomain = (id: string, name: string): Promise<void> => {
  return del(`/api/services/${id}/domains/${encodeURIComponent(name)}`);
};
