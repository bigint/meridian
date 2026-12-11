import { field } from "@/lib/api/action";
import { del, patch, post } from "@/lib/api/client";
import type { Created, ProjectInput, ServiceInput } from "@/lib/api/types";

export const createProject = (form: FormData) => {
  return post<Created>("/api/projects", {
    name: field(form, "name").trim()
  } satisfies ProjectInput);
};

export const renameProject = (id: string, form: FormData): Promise<void> => {
  return patch(`/api/projects/${id}`, {
    name: field(form, "name").trim()
  } satisfies ProjectInput);
};

export const deleteProject = (id: string): Promise<void> => {
  return del(`/api/projects/${id}`);
};

const inputOf = (form: FormData): ServiceInput => {
  const name = field(form, "name").trim();
  if (field(form, "kind") === "image") {
    const username = field(form, "registry_username").trim();
    const password = field(form, "registry_password");
    return {
      name,
      source: { kind: "image", image: field(form, "image").trim() },
      port: Number(field(form, "port")),
      registry: username || password ? { username, password } : null
    };
  }
  return {
    name,
    source: {
      kind: "repo",
      repo: field(form, "repo"),
      branch: field(form, "branch").trim(),
      root_dir: field(form, "root_dir").trim(),
      dockerfile_path: field(form, "dockerfile_path").trim()
    }
  };
};

const addService = (projectId: string, input: ServiceInput) => {
  return post<Created>(`/api/projects/${projectId}/services`, input);
};

export const createService = (projectId: string, form: FormData) => {
  return addService(projectId, inputOf(form));
};

// If the service can't be made, the empty project is taken back so a retry can use the name.
export const launchService = async (form: FormData) => {
  const input = inputOf(form);
  const project = await post<Created>("/api/projects", {
    name: input.name
  } satisfies ProjectInput);
  try {
    return await addService(project.id, input);
  } catch (error) {
    await del(`/api/projects/${project.id}`).catch(() => {});
    throw error;
  }
};
