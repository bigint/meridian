import { useId } from "react";
import { Section, SectionHeader, SectionTitle } from "@/components/page";
import { type Window, WindowNote } from "@/components/service/window";

export const Panel = ({
  title,
  note,
  window,
  children
}: {
  title: string;
  note: string;
  window: Pick<Window, "notes">;
  children: React.ReactNode;
}) => {
  const id = useId();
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
