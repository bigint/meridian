import { PinnedImage } from "@/components/deployment/image";
import type { Deployment } from "@/components/service/deployment";
import { NoValue } from "@/components/ui/text";

// What a deployment ran: its commit, or for an image service its image. One
// line, cut to the column; the whole text is its tooltip.
export const What = ({ deployment }: { deployment: Deployment }) => {
  if (deployment.commit_sha) {
    const message = deployment.commit_message?.split("\n")[0] ?? "";
    return (
      <div className="flex min-w-0 items-baseline gap-2">
        <code className="shrink-0 text-ink-muted">
          {deployment.commit_sha.slice(0, 7)}
        </code>
        <span
          className="min-w-0 truncate text-ink"
          data-tooltip={deployment.commit_message}
          // biome-ignore lint/a11y/noNoninteractiveTabindex: focus is how a keyboard reads the cut-off message
          tabIndex={0}
        >
          {message}
        </span>
      </div>
    );
  }
  if (deployment.image) {
    return <PinnedImage image={deployment.image} className="text-xs" />;
  }
  return <NoValue />;
};
