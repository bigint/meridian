import { field, Invalid } from "@/lib/api/action";
import { ApiError, api, data, done } from "@/lib/api/client";
import type { components } from "@/lib/api/schema";

type Settings = components["schemas"]["ServiceSettings"];
type Policy = components["schemas"]["ServiceRestart"]["policy"];

// The changes a service's pages make through the API. Each answers with
// what the API made, or throws an ApiError, or Invalid for a form the
// browser refuses before asking.

const at = (id: string) => ({ params: { path: { id } } });

// The fields each Settings section edits. A section's form sends only its
// own, so saving one section never undoes what another one staged.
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

// whole reads a whole number field: NaN when it isn't one.
const whole = (value: string): number => {
  const text = value.trim();
  return /^\d+$/.test(text) ? Number(text) : NaN;
};

// limit reads a field that may be left blank for no limit, as 0.
const limit = (value: string): number => {
  return value.trim() === "" ? 0 : whole(value);
};

// millicores reads a CPU limit in cores, such as 0.5, as thousandths of a
// core: 0 when blank, NaN when it isn't a number.
const millicores = (value: string): number => {
  const text = value.trim();
  if (text === "") return 0;
  return /^\d*\.?\d+$/.test(text) ? Math.round(Number(text) * 1000) : NaN;
};

// edited is base with what a section's form says laid over it.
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
  // A text field the form doesn't have keeps its value.
  const text = (name: string): string | undefined =>
    form.has(name) ? field(form, name).trim() : undefined;
  switch (section) {
    case "source":
      if (next.source.kind === "image") {
        next.source.image = text("image") ?? next.source.image;
      } else {
        next.source.branch = text("branch") ?? next.source.branch;
        next.source.root_dir = text("root_dir") ?? next.source.root_dir;
        // One pattern a line; blank lines are dropped.
        next.watch_paths =
          text("watch_paths")
            ?.split("\n")
            .map((line) => line.trim())
            .filter(Boolean) ?? next.watch_paths;
        // An unticked box isn't sent at all. Only a repository's pushes
        // deploy on their own; an image's new tag is pulled by hand.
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

// saveDraft stages one Settings section of service id. It reads the service
// first and lays the section over its draft (or its settings), so only what
// the form edits changes. Nothing deploys until the changes are applied.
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

// discardDraft drops service id's staged settings.
export const discardDraft = (id: string): Promise<void> => {
  return done(api.DELETE("/api/services/{id}/draft", at(id)));
};

// applyChanges deploys service id's staged changes, with a build when they
// need one: the deployment it queued.
export const applyChanges = (id: string) => {
  return data(api.POST("/api/services/{id}/apply", at(id)));
};

// redeploy deploys service id again as it is set.
export const redeploy = (id: string) => {
  return data(api.POST("/api/services/{id}/redeploy", at(id)));
};

// deployLatest builds service id's branch at its newest commit, or pulls
// its image's tag, with auto-deploy on or off. `started` is false when the
// image is the one already running or deploying: that deployment, and
// nothing new.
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

// retryDeployment builds a failed or cancelled deployment's commit again,
// with the service as it is set now: the deployment it queued.
export const retryDeployment = (id: string) => {
  return data(api.POST("/api/deployments/{id}/retry", at(id)));
};

// rollback deploys deployment id again, with its image, settings and
// variables. Meridian pauses auto-deploy, so the next push can't undo it.
export const rollback = (id: string) => {
  return data(api.POST("/api/deployments/{id}/rollback", at(id)));
};

// cancelDeployment stops a queued or building deployment.
export const cancelDeployment = (id: string): Promise<void> => {
  return done(api.POST("/api/deployments/{id}/cancel", at(id)));
};

// setServiceNodes stages the nodes ticked in the form for service id. They
// move it when the changes deploy: copies start on the new ones, and the
// ones left out serve until those are healthy.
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

// resumeAutoDeploy turns deploying on push back on after a rollback.
export const resumeAutoDeploy = (id: string): Promise<void> => {
  return done(
    api.POST("/api/services/{id}/auto-deploy", {
      ...at(id),
      body: { paused: false }
    })
  );
};

// saveVariables replaces service id's variables with the table's rows. A
// row with no name is dropped. They deploy with the next apply.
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

// saveRegistry keeps the credentials service id's private registry takes.
// They apply at once: the next pull signs in with them.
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

// removeRegistry forgets service id's registry credentials, at once.
export const removeRegistry = (id: string): Promise<void> => {
  return done(api.DELETE("/api/services/{id}/registry", at(id)));
};

// deleteService deletes service id; Meridian removes it from its server.
export const deleteService = (id: string): Promise<void> => {
  return done(api.DELETE("/api/services/{id}", at(id)));
};

// addDomain serves the service on one more domain. It takes effect
// at once: domains aren't staged.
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

// removeDomain stops serving the service on one of its own domains.
export const removeDomain = (id: string, name: string): Promise<void> => {
  return done(
    api.DELETE("/api/services/{id}/domains/{name}", {
      params: { path: { id, name } }
    })
  );
};
