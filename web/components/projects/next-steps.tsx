"use client";

import { duration } from "@/lib/time";
import { useTypicalDeploy } from "./usage";

const steps = {
  repo: [
    [
      "1",
      "Build",
      "Meridian clones the repository at the branch and builds the image. Logs stream live."
    ],
    ["2", "Push the image", "It is stored where every node can pull it."],
    [
      "3",
      "Start on every node",
      "Each node the project uses pulls the image over the tailnet and starts a copy."
    ],
    ["4", "Health check", "Traffic switches to it once it is healthy."]
  ],
  image: [
    [
      "1",
      "Check the image",
      "Meridian resolves the tag so every node runs the same bytes."
    ],
    [
      "2",
      "Pull on every node",
      "Each node the project uses pulls straight from the registry. No build step."
    ],
    ["3", "Start on every node", "Each of those nodes starts a copy."],
    ["4", "Health check", "Traffic switches to it once it is healthy."]
  ],
  empty: [
    ["1", "Create the project", "It shows up in Projects with no services."],
    [
      "2",
      "Add a service",
      "From a repository or an image, whenever you are ready."
    ],
    [
      "3",
      "Set variables and domains",
      "Per service, before or after the first deploy."
    ],
    ["4", "Deploy", "Same build, start and health check as any other service."]
  ]
} as const;

const colors = ["bg-chart-1", "bg-chart-2", "bg-chart-3", "bg-ok"];

// "What happens next": the path from the button to a running service.
export const NextSteps = ({
  source
}: {
  source: "repo" | "image" | "empty";
}) => {
  const typical = useTypicalDeploy(source === "image" ? "image" : "repo");
  return (
    <aside
      aria-labelledby="next-h"
      className="flex min-w-0 flex-[1_1_300px] flex-col gap-4 rounded-card border border-line bg-surface p-4"
    >
      <div className="flex flex-col gap-0.5">
        <h2 id="next-h" className="text-sm font-semibold">
          What happens next
        </h2>
        <span className="text-xs text-ink-muted">
          After you press {source === "empty" ? "Create project" : "Deploy"}
        </span>
      </div>
      <ol className="flex flex-col">
        {steps[source].map(([n, title, body], i) => (
          <li key={n} className="flex gap-3">
            <div className="flex flex-col items-center">
              <span className="grid size-6 place-items-center rounded-full border border-line-strong bg-canvas text-xs font-medium">
                {n}
              </span>
              {i < 3 && <span className="min-h-3 w-px flex-1 bg-line-strong" />}
            </div>
            <div className="flex min-w-0 flex-col gap-0.5 pb-4">
              <span className="flex items-center gap-2 text-sm font-medium">
                <i
                  aria-hidden="true"
                  className={`block h-1 w-2.5 rounded-full ${colors[i]}`}
                />
                {title}
              </span>
              <span className="text-xs text-ink-muted">{body}</span>
            </div>
          </li>
        ))}
      </ol>
      {source !== "empty" && typical && (
        <div className="flex flex-col gap-1 border-t border-line pt-3 text-xs text-ink-muted">
          <div className="flex justify-between">
            <span>A typical first deploy</span>
            <span className="text-ink">{duration(typical.seconds)}</span>
          </div>
          <span>
            The middle of the last {typical.count} finished{" "}
            {source === "image" ? "image" : "repository"} deploys on this fleet.
          </span>
        </div>
      )}
    </aside>
  );
};
