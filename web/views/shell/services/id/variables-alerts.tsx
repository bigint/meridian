import { Alert } from "@/components/ui/alert";
import { Button } from "@/components/ui/button";
import { toSentence } from "@/lib/text";

export const VariablesAlerts = ({
  error,
  listed,
  marked,
  conflict,
  elsewhere,
  clashes,
  onBringIn,
  onStartOver
}: {
  error?: string;
  listed: [string, string[]][];
  marked: boolean;
  conflict: boolean;
  elsewhere: boolean;
  clashes: string[];
  onBringIn: () => void;
  onStartOver: () => void;
}) => {
  return (
    <>
      {error && (
        <Alert tone="bad">
          <p>{error}</p>
        </Alert>
      )}
      {marked && (
        <Alert tone="bad" title="Meridian didn't save the variables">
          <p>
            Every value needs a name of its own. Fix the marked rows, then save.
          </p>
        </Alert>
      )}
      {listed.length > 0 && (
        <Alert tone="bad" title="Meridian didn't save the variables">
          <ul>
            {listed.map(([key, messages]) => (
              <li key={key}>
                {key} {toSentence(messages)}
              </li>
            ))}
          </ul>
        </Alert>
      )}

      {elsewhere ? (
        <Alert
          tone="warn"
          title="Changed elsewhere"
          actions={
            <>
              <Button type="button" size="small" onClick={onBringIn}>
                Bring in their changes
              </Button>
              <Button
                type="button"
                variant="plain"
                size="small"
                onClick={onStartOver}
              >
                Drop my edits
              </Button>
            </>
          }
        >
          <p>
            The saved variables changed since this page read them, so yours
            can&apos;t be saved yet. Bring in their changes, then save: your
            edits stay.
          </p>
          {clashes.length > 0 && (
            <p>
              Changed here and there: {toSentence(clashes)}. Yours replaces
              theirs.
            </p>
          )}
        </Alert>
      ) : (
        conflict && (
          <Alert tone="warn" title="Changed elsewhere">
            <p>
              The saved variables changed since this page read them, so yours
              weren&apos;t saved. Your edits are still here: save again.
            </p>
          </Alert>
        )
      )}
    </>
  );
};
