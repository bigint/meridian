import { field, Invalid } from "@/lib/api/action";
import { api, data, done } from "@/lib/api/client";
import type { components } from "@/lib/api/schema";

type Input = components["schemas"]["ServiceInput"];

export const createProject = (form: FormData) => {
  return data(
    api.POST("/api/projects", { body: { name: field(form, "name").trim() } })
  );
};

export const renameProject = (id: string, form: FormData): Promise<void> => {
  return done(
    api.PATCH("/api/projects/{id}", {
      params: { path: { id } },
      body: { name: field(form, "name").trim() }
    })
  );
};

export const deleteProject = (id: string): Promise<void> => {
  return done(api.DELETE("/api/projects/{id}", { params: { path: { id } } }));
};

const inputOf = (form: FormData): Input => {
  const name = field(form, "name").trim();
  if (field(form, "kind") === "image") {
    const port = field(form, "port").trim();
    if (!/^\d+$/.test(port)) throw new Invalid({ port: ["is not a number"] });
    const username = field(form, "registry_username").trim();
    const password = field(form, "registry_password");
    return {
      name,
      source: { kind: "image", image: field(form, "image").trim() },
      port: Number(port),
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

const addService = (projectId: string, input: Input) => {
  return data(
    api.POST("/api/projects/{id}/services", {
      params: { path: { id: projectId } },
      body: input
    })
  );
};

export const createService = (projectId: string, form: FormData) => {
  return addService(projectId, inputOf(form));
};

// If the service can't be made, the empty project is taken back so a retry can use the name.
export const launchService = async (form: FormData) => {
  const input = inputOf(form);
  const project = await data(
    api.POST("/api/projects", { body: { name: input.name } })
  );
  try {
    return await addService(project.id, input);
  } catch (error) {
    await done(
      api.DELETE("/api/projects/{id}", {
        params: { path: { id: project.id } }
      })
    ).catch(() => {});
    throw error;
  }
};
