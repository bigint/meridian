import { field, Invalid } from "@/lib/api/action";
import { api, data, done } from "@/lib/api/client";
import type { components } from "@/lib/api/schema";

type Settings = components["schemas"]["ServiceSettings"];
type Policy = components["schemas"]["ServiceRestart"]["policy"];

// The changes a service's pages make through the API. Each answers with
// what the API made, or throws an ApiError, or Invalid for a form the
// browser refuses before asking.

const at = (id: number) => ({ params: { path: { id } } });

// The fields each Settings section edits. A section's form sends only its
// own, so saving one section never undoes what another one staged.
const sections = {
  source: ["branch", "root_dir", "image", "auto_deploy"],
  build: ["dockerfile_path", "build_command", "start_command"],
  networking: ["port"],
  deploy: ["health_path", "restart_policy", "max_retries", "volume_path"]
} as const;

export type Section = keyof typeof sections;

// whole reads a whole number field: NaN when it isn't one.
const whole = (value: string): number => {
  const text = value.trim();
  return /^\d+$/.test(text) ? Number(text) : NaN;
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
      return next;
    }
  }
};

// saveDraft stages one Settings section of service id. It reads the service
// first and lays the section over its draft (or its settings), so only what
// the form edits changes. Nothing deploys until the changes are applied.
export const saveDraft = async (id: number, form: FormData): Promise<void> => {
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
export const discardDraft = (id: number): Promise<void> => {
  return done(api.DELETE("/api/services/{id}/draft", at(id)));
};

// applyChanges deploys service id's staged changes, with a build when they
// need one: the deployment it queued.
export const applyChanges = (id: number) => {
  return data(api.POST("/api/services/{id}/apply", at(id)));
};

// redeploy deploys service id again as it is set.
export const redeploy = (id: number) => {
  return data(api.POST("/api/services/{id}/redeploy", at(id)));
};

// deployLatest builds service id's branch at its newest commit, with
// auto-deploy on or off: the deployment it queued.
export const deployLatest = (id: number) => {
  return data(api.POST("/api/services/{id}/deploy-latest", at(id)));
};

// retryDeployment builds a failed or cancelled deployment's commit again,
// with the service as it is set now: the deployment it queued.
export const retryDeployment = (id: number) => {
  return data(api.POST("/api/deployments/{id}/retry", at(id)));
};

// rollback deploys deployment id again, with its image, settings and
// variables. Meridian pauses auto-deploy, so the next push can't undo it.
export const rollback = (id: number) => {
  return data(api.POST("/api/deployments/{id}/rollback", at(id)));
};

// cancelDeployment stops a queued or building deployment.
export const cancelDeployment = (id: number): Promise<void> => {
  return done(api.POST("/api/deployments/{id}/cancel", at(id)));
};

// resumeAutoDeploy turns deploying on push back on after a rollback.
export const resumeAutoDeploy = (id: number): Promise<void> => {
  return done(
    api.POST("/api/services/{id}/auto-deploy", {
      ...at(id),
      body: { paused: false }
    })
  );
};

// saveVariables replaces service id's variables with the table's rows. A
// row with no name is dropped. They deploy with the next apply.
export const saveVariables = (id: number, form: FormData): Promise<void> => {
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

// deleteService deletes service id; Meridian removes it from its server.
export const deleteService = (id: number): Promise<void> => {
  return done(api.DELETE("/api/services/{id}", at(id)));
};

// addDomain serves the service on one more domain. It takes effect
// at once: domains aren't staged.
export const addDomain = async (id: number, form: FormData): Promise<void> => {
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
export const removeDomain = (id: number, name: string): Promise<void> => {
  return done(
    api.DELETE("/api/services/{id}/domains/{name}", {
      params: { path: { id, name } }
    })
  );
};
