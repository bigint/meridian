import { Section, SectionHeader, SectionTitle } from "@/components/page";
import { type Window, WindowNote } from "@/components/service/window";
import { parameterize } from "@/lib/text";

// A titled block of the page with a quiet note at the far end.
export const Panel = ({
  title,
  note,
  window,
  children
}: {
  title: string;
  note: string;
  // What the answer covers; its warnings are said under the title.
  window: Pick<Window, "notes">;
  children: React.ReactNode;
}) => {
  const id = `traffic-${parameterize(title)}`;
  return (
    <Section aria-labelledby={id}>
      <SectionHeader>
        <SectionTitle id={id}>{title}</SectionTitle>
        <span className="text-xs text-ink-muted">{note}</span>
      </SectionHeader>
      <WindowNote window={window} />
      {children}
    </Section>
  );
};
