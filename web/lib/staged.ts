import type { components } from "@/lib/api/schema";

type Settings = components["schemas"]["ServiceSettings"];

// staged names the settings a draft changes, in the order of the Settings
// tab. Each name is one of the API's pending_changes.
export const staged = (
  settings: Settings,
  draft: Settings | null
): string[] => {
  if (!draft) return [];
  const a = settings;
  const b = draft;
  // A blank setting and a missing one are the same, as the API counts them.
  const differ = (x?: string, y?: string) => (x ?? "") !== (y ?? "");
  const names: [boolean, string][] = [
    [a.source.kind !== b.source.kind, "source"],
    [differ(a.source.repo, b.source.repo), "repository"],
    [differ(a.source.branch, b.source.branch), "branch"],
    [differ(a.source.root_dir, b.source.root_dir), "root directory"],
    [
      (a.watch_paths ?? []).join("\n") !== (b.watch_paths ?? []).join("\n"),
      "watch paths"
    ],
    [differ(a.source.image, b.source.image), "image"],
    [a.auto_deploy !== b.auto_deploy, "auto-deploy"],
    [
      differ(a.source.dockerfile_path, b.source.dockerfile_path),
      "Dockerfile path"
    ],
    [differ(a.build_command, b.build_command), "build command"],
    [differ(a.start_command, b.start_command), "start command"],
    [a.port !== b.port, "port"],
    [differ(a.health_path, b.health_path), "health check path"],
    [a.health_timeout !== b.health_timeout, "health check timeout"],
    [
      a.restart.policy !== b.restart.policy ||
        a.restart.max_retries !== b.restart.max_retries,
      "restart policy"
    ],
    [differ(a.volume_path, b.volume_path), "volume"],
    [a.one_node !== b.one_node, "nodes"],
    [a.memory_mib !== b.memory_mib, "memory limit"],
    [a.cpu_millicores !== b.cpu_millicores, "CPU limit"]
  ];
  return names.filter(([changed]) => changed).map(([, name]) => name);
};
