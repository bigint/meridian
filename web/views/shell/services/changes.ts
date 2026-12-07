import { field, Invalid } from "@/lib/api/action";
import { ApiError, api, data, done } from "@/lib/api/client";
import type { components } from "@/lib/api/schema";

type Settings = components["schemas"]["ServiceSettings"];
type Policy = components["schemas"]["ServiceRestart"]["policy"];

const at = (id: string) => ({ params: { path: { id } } });

// A section's form sends only its own fields, so saving one never undoes another's.
const sections = {
  source: ["branch", "root_dir", "watch_paths", "image", "auto_deploy"],
  build: ["dockerfile_path", "build_command", "start_command"],
  networking: ["port"],
  deploy: [
    "health_path",
    "health_timeout",
    "restart_policy",
    "max_retries",
    "volume_path",
    "memory_mib",
    "cpus"
  ]
} as const;

export type Section = keyof typeof sections;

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
      next.volume_path = text("volume_path") ?? next.volume_path;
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
  if (!(raw in sections)) throw new Error(`No settings section ${raw}`);
  const current = await data(api.GET("/api/services/{id}", at(id)));
  const settings = edited(
    current.draft ?? current.settings,
    raw as Section,
    form
  );
  if (!("source" in settings)) throw new Invalid(settings);
  await done(
    api.PATCH("/api/services/{id}/draft", {
      ...at(id),
      body: { settings: settings as Settings }
    })
  );
};

export const discardDraft = (id: string): Promise<void> => {
  return done(api.DELETE("/api/services/{id}/draft", at(id)));
};

export const applyChanges = (id: string) => {
  return data(api.POST("/api/services/{id}/apply", at(id)));
};

export const redeploy = (id: string) => {
  return data(api.POST("/api/services/{id}/redeploy", at(id)));
};

export const deployLatest = async (id: string) => {
  const {
    data: deployment,
    error,
    response
  } = await api.POST("/api/services/{id}/deploy-latest", at(id));
  if (!response.ok || deployment === undefined) {
    throw new ApiError(response.status, error);
  }
  return { deployment, started: response.status === 201 };
};

export const retryDeployment = (id: string) => {
  return data(api.POST("/api/deployments/{id}/retry", at(id)));
};

export const rollback = (id: string) => {
  return data(api.POST("/api/deployments/{id}/rollback", at(id)));
};

export const cancelDeployment = (id: string): Promise<void> => {
  return done(api.POST("/api/deployments/{id}/cancel", at(id)));
};

export const setServiceNodes = (id: string, form: FormData): Promise<void> => {
  const nodeIds = form.getAll("node").map(String);
  if (nodeIds.length === 0) {
    throw new Invalid({ node_ids: ["Pick at least one node."] });
  }
  return done(
    api.PUT("/api/services/{id}/nodes", {
      ...at(id),
      body: { node_ids: nodeIds }
    })
  );
};

export const resumeAutoDeploy = (id: string): Promise<void> => {
  return done(
    api.POST("/api/services/{id}/auto-deploy", {
      ...at(id),
      body: { paused: false }
    })
  );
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
  return done(
    api.PUT("/api/services/{id}/variables", { ...at(id), body: { vars } })
  );
};

export const saveRegistry = async (id: string, form: FormData) => {
  const username = field(form, "username").trim();
  const password = field(form, "password");
  const missing: Record<string, string[]> = {};
  if (username === "") missing.username = ["is required"];
  if (password === "") missing.password = ["is required"];
  if (Object.keys(missing).length > 0) throw new Invalid(missing);
  await done(
    api.PUT("/api/services/{id}/registry", {
      ...at(id),
      body: { username, password }
    })
  );
};

export const removeRegistry = (id: string): Promise<void> => {
  return done(api.DELETE("/api/services/{id}/registry", at(id)));
};

export const deleteService = (id: string): Promise<void> => {
  return done(api.DELETE("/api/services/{id}", at(id)));
};

export const addDomain = async (id: string, form: FormData): Promise<void> => {
  const name = field(form, "name").trim();
  if (name === "") throw new Invalid({ name: ["can't be blank"] });
  await done(
    api.POST("/api/services/{id}/domains", {
      params: { path: { id } },
      body: { name }
    })
  );
};

export const removeDomain = (id: string, name: string): Promise<void> => {
  return done(
    api.DELETE("/api/services/{id}/domains/{name}", {
      params: { path: { id, name } }
    })
  );
};
