import { field } from "@/lib/api/action";
import { api, data, done } from "@/lib/api/client";
import type { components } from "@/lib/api/schema";

// The changes the Projects pages make through the API.

type Source = components["schemas"]["ServiceSource"];
type Input = { name: string; source: Source };

// createProject makes an empty project.
export function createProject(form: FormData) {
  return data(
    api.POST("/api/projects", { body: { name: field(form, "name").trim() } })
  );
}

// deleteProject deletes project id and its services; Meridian removes them
// from their nodes.
export function deleteProject(id: number): Promise<void> {
  return done(api.DELETE("/api/projects/{id}", { params: { path: { id } } }));
}

// repoChoice reads the repository picker's value, "<installation>:<owner/name>".
// Installation 0 is a repository read with GITHUB_TOKEN, not through the App.
function repoChoice(value: string): { installation: number; repo: string } {
  const at = value.indexOf(":");
  const installation = at > 0 ? Number(value.slice(0, at)) : NaN;
  return Number.isSafeInteger(installation) && installation >= 0
    ? { installation, repo: value.slice(at + 1) }
    : { installation: 0, repo: "" };
}

// inputOf reads the new-service form: a GitHub repo or an image.
function inputOf(form: FormData): Input {
  const name = field(form, "name").trim();
  if (field(form, "kind") === "image") {
    return {
      name,
      source: { kind: "image", image: field(form, "image").trim() }
    };
  }
  const { installation, repo } = repoChoice(field(form, "repo"));
  return {
    name,
    source: {
      kind: "repo",
      repo,
      branch: field(form, "branch").trim(),
      root_dir: field(form, "root_dir").trim(),
      installation_id: installation
    }
  };
}

// addService makes the service in project projectId, which queues its
// first deployment.
function addService(projectId: number, { name, source }: Input) {
  return data(
    api.POST("/api/projects/{id}/services", {
      params: { path: { id: projectId } },
      body: { name, source }
    })
  );
}

// createService makes a service in project projectId from the new-service
// form, a GitHub repo or an image, which queues its first deployment.
export function createService(projectId: number, form: FormData) {
  return addService(projectId, inputOf(form));
}

// launchService starts a new project from a GitHub repo or an image: a
// project named after the service, holding it. If the service can't be
// made, the empty project is taken back so a retry can use the name.
export async function launchService(form: FormData) {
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
}
