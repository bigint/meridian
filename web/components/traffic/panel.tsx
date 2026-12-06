import { Section, SectionHeader, SectionTitle } from "@/components/page";
import { parameterize } from "@/lib/text";
import { shortenedMessages, type Warning } from "./series";

// A titled block of the page with a quiet note at the far end.
export const Panel = ({
  title,
  note,
  warnings,
  children
}: {
  title: string;
  note?: string;
  // The answer's warnings; a range cut short is said under the title.
  warnings?: readonly Warning[];
  children: React.ReactNode;
}) => {
  const id = `traffic-${parameterize(title)}`;
  return (
    <Section aria-labelledby={id}>
      <SectionHeader>
        <SectionTitle id={id}>{title}</SectionTitle>
        {note && <span className="text-xs text-ink-muted">{note}</span>}
      </SectionHeader>
      {shortenedMessages(warnings).map((m) => (
        <p key={m} className="text-xs text-ink-faint">
          {m}, so this window is shorter than the range.
        </p>
      ))}
      {children}
    </Section>
  );
};
