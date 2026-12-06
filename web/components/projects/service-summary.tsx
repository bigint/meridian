import { Alert } from "@/components/ui/alert";
import { Facts } from "@/components/ui/facts";
import { Tile } from "./parts";

export type Draft =
  | { kind: "repo"; name: string; repo: string; branch: string; root: string }
  | {
      kind: "image";
      name: string;
      image: string;
      port: string;
      // The private registry's username; blank for a public image.
      username: string;
    };

// "What will be created": the service as the form stands, beside the form.
export const ServiceSummary = ({
  draft,
  position,
  sharing
}: {
  draft: Draft;
  // Its place among the project's services: 5 for "5th service".
  position: number;
  // The project's other services built from the same repository.
  sharing: string[];
}) => {
  const ordinal = `${position}${["th", "st", "nd", "rd"][position % 100 > 10 && position % 100 < 14 ? 0 : position % 10 < 4 ? position % 10 : 0]}`;
  return (
    <aside
      aria-labelledby="sum-h"
      className="flex min-w-0 flex-[1_1_300px] flex-col gap-4 rounded-card border border-line bg-canvas p-4"
    >
      <h2 id="sum-h" className="text-sm font-semibold">
        What will be created
      </h2>
      <div className="flex items-center gap-2.5">
        <Tile icon={draft.kind === "repo" ? "repo" : "image"} />
        <div className="flex min-w-0 flex-col gap-0.5">
          <span className="truncate text-sm font-semibold">
            {draft.name || "Unnamed service"}
          </span>
          <span className="text-xs text-ink-muted">
            {ordinal} service in this project
          </span>
        </div>
      </div>
      <Facts className="text-xs">
        <dt>Source</dt>
        <dd className="font-mono">
          {draft.kind === "repo"
            ? `${draft.repo} · ${draft.branch}${draft.root && draft.root !== "/" ? ` · ${draft.root}` : ""}`
            : draft.image || "No image yet"}
        </dd>
        <dt>Build</dt>
        <dd>
          {draft.kind === "repo"
            ? "Built by Meridian from the repository"
            : "None. The server pulls the image."}
        </dd>
        <dt>Port</dt>
        <dd>
          <span className="font-mono">
            {draft.kind === "image" ? draft.port || "8080" : "8080"}
          </span>
          , set as PORT. The domains' requests and health checks go there.
        </dd>
        {draft.kind === "image" && (
          <>
            <dt>Registry</dt>
            <dd>
              {draft.username
                ? `Signed in as ${draft.username}`
                : "Pulled without signing in"}
            </dd>
          </>
        )}
        <dt>Domain</dt>
        <dd className="text-ink-muted">
          None. Add one after the first deploy.
        </dd>
        <dt>Variables</dt>
        <dd>None yet. Set them on the service before it needs them.</dd>
        <dt>Auto-deploy</dt>
        <dd>
          {draft.kind === "repo"
            ? `On for pushes to ${draft.branch}`
            : "Off. Settings → Source turns it on, to deploy when the tag moves."}
        </dd>
      </Facts>
      {draft.kind === "repo" && sharing.length > 0 && (
        <Alert tone="info" live={false}>
          <p className="text-xs">
            A push to {draft.repo} will now redeploy {sharing.join(", ")} and{" "}
            {draft.name || "this service"}, each from its own root directory.
          </p>
        </Alert>
      )}
    </aside>
  );
};
