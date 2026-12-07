import { TimeAgo } from "@/components/page";
import type { LastDeploy, Project } from "@/lib/api/types";
import { deploymentLook, isBusy, type Look } from "@/lib/states";
import { shortId } from "@/lib/uuid";
import type { ServiceSummary } from "./data";

type Last = LastDeploy;

export type ProjectRow = {
  project: Project;
  services: ServiceSummary[] | undefined;
  health: Look;
  newest: Last | undefined;
};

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
    label: `${d.service_name} #${shortId(d.id)}`
  } as const;
};
