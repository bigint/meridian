import { Icon } from "@/components/icon";
import { ButtonLink } from "@/components/ui/button";

// Previous and next links around a page's label, for a list read a page at
// a time. Nothing when there is only the one page.
export const Pagination = ({
  label,
  previous,
  next,
  previousLabel = "Previous",
  nextLabel = "Next"
}: {
  label: string;
  previous?: string;
  next?: string;
  previousLabel?: string;
  nextLabel?: string;
}) => {
  if (!previous && !next) return null;
  return (
    <nav className="flex items-center justify-between gap-3" aria-label="Pages">
      {previous ? (
        <ButtonLink href={previous} size="small">
          <Icon name="previous" />
          {previousLabel}
        </ButtonLink>
      ) : (
        <span />
      )}
      <span className="text-xs text-ink-muted">{label}</span>
      {next ? (
        <ButtonLink href={next} size="small">
          <span>{nextLabel}</span>
          <Icon name="next" />
        </ButtonLink>
      ) : (
        <span />
      )}
    </nav>
  );
};
