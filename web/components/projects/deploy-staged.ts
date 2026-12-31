import { whyOf } from "@/lib/api/action";
import { pluralize } from "@/lib/text";

// What the toasts say: how many deploy, and each that doesn't, by name.
export const deployedStaged = (
  names: string[],
  results: PromiseSettledResult<unknown>[]
): { notice?: string; problem?: string } => {
  const failed = results.flatMap((result, i) =>
    result.status === "rejected"
      ? [`${names[i]} didn't deploy: ${whyOf(result.reason)}`]
      : []
  );
  const started = results.length - failed.length;
  return {
    notice:
      started > 0 ? `Deploying ${pluralize(started, "service")}.` : undefined,
    problem: failed.length > 0 ? failed.join(" ") : undefined
  };
};
