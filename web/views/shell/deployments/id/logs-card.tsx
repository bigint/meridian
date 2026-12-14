import { Card } from "@/components/ui/card";

export type LogTab = "runtime" | "build";

const TABS: [LogTab, string][] = [
  ["runtime", "Runtime logs"],
  ["build", "Build log"]
];

export const LogsCard = ({
  tab,
  onTab,
  runtime,
  build
}: {
  tab: LogTab;
  onTab: (tab: LogTab) => void;
  runtime: React.ReactNode;
  build: React.ReactNode;
}) => {
  return (
    <Card as="section" aria-label="Logs" id="logs" className="scroll-mt-4">
      <div
        role="tablist"
        aria-label="Logs"
        className="flex gap-5 border-b border-line px-4 text-sm font-semibold"
      >
        {TABS.map(([value, label]) => (
          <button
            key={value}
            type="button"
            role="tab"
            id={`tab-${value}`}
            aria-selected={tab === value}
            aria-controls={`panel-${value}`}
            className="-mb-px cursor-pointer border-b-2 border-transparent py-2.5 text-ink-muted hover:text-ink aria-selected:border-accent aria-selected:text-ink"
            onClick={() => onTab(value)}
          >
            {label}
          </button>
        ))}
      </div>
      <div role="tabpanel" id={`panel-${tab}`} aria-labelledby={`tab-${tab}`}>
        {tab === "runtime" ? runtime : build}
      </div>
    </Card>
  );
};
