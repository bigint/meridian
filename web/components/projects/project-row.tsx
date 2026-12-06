import { TimeAgo } from "@/components/page";
import type { components } from "@/lib/api/schema";
import { deploymentLook, isBusy, type Look } from "@/lib/states";
import { shortId } from "@/lib/uuid";
import type { ServiceSummary, tileOf } from "./data";

type Project = components["schemas"]["Project"];
type Last = components["schemas"]["LastDeploy"];

// One project as the projects list shows it, as a card or a table row.
// services is undefined until the project's own read answers.
export type ProjectRow = {
  project: Project;
  services: ServiceSummary[] | undefined;
  health: Look;
  // The project's services couldn't be read.
  unread: boolean;
  requests: ReturnType<typeof tileOf>;
  cpu: ReturnType<typeof tileOf>;
  memory: ReturnType<typeof tileOf>;
  newest: Last | undefined;
  // Why its history couldn't be read, if it couldn't.
  error: unknown;
  // When its newest deploy began, ms; 0 for none.
  at: number;
};

// What a project's newest deployment says, for its card and table row.
export const lastDeploy = (d: Last | undefined) => {
  if (!d) return undefined;
  const look = deploymentLook(d.status);
  const when =
    d.status === "failed" ? (
      <>
        failed <TimeAgo time={d.created_at} />
      </>
    ) : isBusy(d.status) ? (
      <>{d.status} now</>
    ) : (
      <TimeAgo time={d.created_at} />
    );
  return {
    look,
    when,
    label: `${d.service.name} #${shortId(d.id)}`,
    id: d.id
  } as const;
};
