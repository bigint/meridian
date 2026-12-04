import { Card, CardHeader } from "@/components/ui/card";
import { Hint } from "@/components/ui/field";
import { MASK, type Row } from "./env";

// The Variables tab as one .env text. With the values hidden it is a
// read-only view of the rows, each value masked; shown, it is the text to
// edit.
export const RawEditor = ({
  rows,
  showAll,
  raw,
  onChange
}: {
  rows: Row[];
  showAll: boolean;
  raw: string;
  onChange: (text: string) => void;
}) => {
  return (
    <Card>
      <CardHeader title={<label htmlFor="raw-env">Raw .env</label>}>
        <span className="text-xs font-normal text-ink-muted">
          One <span className="font-mono">NAME=value</span> a line. Lines
          starting with #, and a # after a space in an unquoted value, are
          ignored.
        </span>
      </CardHeader>
      <div className="flex flex-col gap-2 p-4">
        <textarea
          id="raw-env"
          className="h-105 max-w-none resize-y font-mono"
          spellCheck={false}
          readOnly={!showAll}
          value={
            showAll
              ? raw
              : rows
                  .filter((r) => r.name.trim() !== "")
                  .map((r) => `${r.name}=${MASK}`)
                  .join("\n")
          }
          onChange={(e) => onChange(e.target.value)}
        />
        <Hint>
          A value in double quotes reads \n, \&quot; and \\ escapes and may run
          over several lines; one in single quotes is taken as it is. Saving
          replaces every variable with what is here. Values stay hidden, and the
          text can&apos;t be edited, until you turn on Show values.
        </Hint>
      </div>
    </Card>
  );
};
