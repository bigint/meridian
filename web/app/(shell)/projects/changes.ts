import { field, Invalid } from "@/lib/api/action";
import { api, data, done } from "@/lib/api/client";
import type { components } from "@/lib/api/schema";

// The changes the Projects pages make through the API.

type Input = components["schemas"]["ServiceInput"];

// createProject makes an empty project.
export const createProject = (form: FormData) => {
  return data(
    api.POST("/api/projects", { body: { name: field(form, "name").trim() } })
  );
};

// renameProject gives project id a new name; its services restart to see
// it as MERIDIAN_PROJECT_NAME.
export const renameProject = (id: string, form: FormData): Promise<void> => {
  return done(
    api.PATCH("/api/projects/{id}", {
      params: { path: { id } },
      body: { name: field(form, "name").trim() }
    })
  );
};

// setProjectNodes limits project id to the nodes ticked in the form, or
// lets it use every node when the form says "all". Its services follow.
export const setProjectNodes = (id: string, form: FormData): Promise<void> => {
  const nodeIds =
    field(form, "runs_on") === "all" ? [] : form.getAll("node").map(String);
  if (field(form, "runs_on") !== "all" && nodeIds.length === 0) {
    throw new Invalid({ node_ids: ["Pick at least one node."] });
  }
  return done(
    api.PATCH("/api/projects/{id}", {
      params: { path: { id } },
      body: { node_ids: nodeIds }
    })
  );
};

// deleteProject deletes project id and its services; Meridian removes them
// from their servers.
export const deleteProject = (id: string): Promise<void> => {
  return done(api.DELETE("/api/projects/{id}", { params: { path: { id } } }));
};

// inputOf reads the new-service form: a GitHub repo, or an image with
// the port it listens on and, for a private registry, its credentials.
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

// addService makes the service in project projectId, which queues its
// first deployment.
const addService = (projectId: string, input: Input) => {
  return data(
    api.POST("/api/projects/{id}/services", {
      params: { path: { id: projectId } },
      body: input
    })
  );
};

// createService makes a service in project projectId from the new-service
// form, a GitHub repo or an image, which queues its first deployment.
export const createService = (projectId: string, form: FormData) => {
  return addService(projectId, inputOf(form));
};

// launchService starts a new project from a GitHub repo or an image: a
// project named after the service, holding it. If the service can't be
// made, the empty project is taken back so a retry can use the name.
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
